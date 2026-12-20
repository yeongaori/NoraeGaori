package play

import (
	"container/list"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
)

const (
	autocompleteCacheTTL       = 5 * time.Minute
	autocompleteCacheCapacity  = 512
	autocompleteDebounceDelay  = 250 * time.Millisecond
	autocompleteGateCapacity   = 1024
	autocompleteGateIdlePeriod = 10 * time.Minute
)

type autocompleteGateState struct {
	generation uint64
	lastSeen   time.Time
}

type autocompleteCacheEntry struct {
	key       string
	choices   []*discordgo.ApplicationCommandOptionChoice
	timestamp time.Time
	element   *list.Element
}

var (
	autocompleteCacheEntries = make(map[string]*autocompleteCacheEntry)
	autocompleteCacheOrder   = list.New()
	autocompleteCacheMutex   sync.Mutex

	autocompleteGates      = make(map[string]*autocompleteGateState)
	autocompleteGatesMutex sync.Mutex
)

func normalizeQuery(query string) string {
	return strings.ToLower(strings.Join(strings.Fields(query), " "))
}

func autocompleteCacheKey(kind, language, query string) string {
	return kind + "|" + language + "|" + query
}

func loadChoices(key string) ([]*discordgo.ApplicationCommandOptionChoice, bool) {
	autocompleteCacheMutex.Lock()
	defer autocompleteCacheMutex.Unlock()

	entry, exists := autocompleteCacheEntries[key]
	if exists == false {
		return nil, false
	}

	if time.Since(entry.timestamp) > autocompleteCacheTTL {
		autocompleteCacheOrder.Remove(entry.element)
		delete(autocompleteCacheEntries, key)
		return nil, false
	}

	autocompleteCacheOrder.MoveToFront(entry.element)

	choices := make([]*discordgo.ApplicationCommandOptionChoice, len(entry.choices))
	copy(choices, entry.choices)
	return choices, true
}

func saveChoices(key string, choices []*discordgo.ApplicationCommandOptionChoice) {
	autocompleteCacheMutex.Lock()
	defer autocompleteCacheMutex.Unlock()

	if entry, exists := autocompleteCacheEntries[key]; exists == true {
		entry.choices = choices
		entry.timestamp = time.Now()
		autocompleteCacheOrder.MoveToFront(entry.element)
		return
	}

	entry := &autocompleteCacheEntry{
		key:       key,
		choices:   choices,
		timestamp: time.Now(),
	}
	entry.element = autocompleteCacheOrder.PushFront(entry)
	autocompleteCacheEntries[key] = entry

	for autocompleteCacheOrder.Len() > autocompleteCacheCapacity {
		oldest := autocompleteCacheOrder.Back()
		if oldest == nil {
			break
		}
		autocompleteCacheOrder.Remove(oldest)
		if evicted, ok := oldest.Value.(*autocompleteCacheEntry); ok == true {
			delete(autocompleteCacheEntries, evicted.key)
		}
	}
}

func loadNearestChoices(kind, language, query string) []*discordgo.ApplicationCommandOptionChoice {
	runes := []rune(query)
	for length := len(runes); length >= minAutocompleteQueryRunes; length-- {
		key := autocompleteCacheKey(kind, language, string(runes[:length]))
		if choices, found := loadChoices(key); found == true {
			return choices
		}
	}
	return nil
}

func autocompleteGateKey(userID, guildID, commandName string) string {
	return userID + "|" + guildID + "|" + commandName
}

func beginAutocomplete(userID, guildID, commandName string) uint64 {
	key := autocompleteGateKey(userID, guildID, commandName)

	autocompleteGatesMutex.Lock()
	defer autocompleteGatesMutex.Unlock()

	now := time.Now()
	state, exists := autocompleteGates[key]
	if exists == false {
		if len(autocompleteGates) >= autocompleteGateCapacity {
			for gateKey, gateState := range autocompleteGates {
				if now.Sub(gateState.lastSeen) > autocompleteGateIdlePeriod {
					delete(autocompleteGates, gateKey)
				}
			}
		}
		state = &autocompleteGateState{}
		autocompleteGates[key] = state
	}

	state.generation++
	state.lastSeen = now
	return state.generation
}

func isLatestAutocomplete(userID, guildID, commandName string, generation uint64) bool {
	key := autocompleteGateKey(userID, guildID, commandName)

	autocompleteGatesMutex.Lock()
	defer autocompleteGatesMutex.Unlock()

	state, exists := autocompleteGates[key]
	if exists == false {
		return false
	}
	return state.generation == generation
}
