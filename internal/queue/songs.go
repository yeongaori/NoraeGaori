package queue

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"noraegaori/internal/database"
	"noraegaori/internal/guild"
	"noraegaori/internal/logger"
)

var ErrSongInQueue = errors.New("song already in queue")
var ErrSongIsCurrent = errors.New("song is the current song")

func CreateQueue(guildID, textChannelID, voiceChannelID string) error {
	release := guild.AcquireLock(guildID)
	defer release()

	_, err := database.DB.Exec(`DELETE FROM songs WHERE guild_id = ?`, guildID)
	if err != nil {
		return fmt.Errorf("failed to delete old songs: %w", err)
	}

	_, err = database.DB.Exec(`DELETE FROM queues WHERE guild_id = ?`, guildID)
	if err != nil {
		return fmt.Errorf("failed to delete old queue: %w", err)
	}

	_, err = database.DB.Exec(
		`INSERT INTO queues (guild_id, text_channel_id, voice_channel_id) VALUES (?, ?, ?)`,
		guildID, textChannelID, voiceChannelID,
	)
	if err != nil {
		return fmt.Errorf("failed to create queue: %w", err)
	}

	InvalidateCache(guildID)
	logger.Debugf("Queue created for guild: %s", guildID)
	return nil
}

func DeleteQueue(guildID string) error {
	release := guild.AcquireLock(guildID)
	defer release()

	_, err := database.DB.Exec(`DELETE FROM songs WHERE guild_id = ?`, guildID)
	if err != nil {
		return fmt.Errorf("failed to delete songs: %w", err)
	}

	_, err = database.DB.Exec(`DELETE FROM queues WHERE guild_id = ?`, guildID)
	if err != nil {
		return fmt.Errorf("failed to delete queue: %w", err)
	}

	InvalidateCache(guildID)
	logger.Debugf("Queue deleted for guild: %s", guildID)
	return nil
}

func DeleteGuildData(guildID string) error {
	release := guild.AcquireLock(guildID)
	defer release()

	_, err := database.DB.Exec(`DELETE FROM songs WHERE guild_id = ?`, guildID)
	if err != nil {
		return fmt.Errorf("failed to delete songs: %w", err)
	}

	_, err = database.DB.Exec(`DELETE FROM queues WHERE guild_id = ?`, guildID)
	if err != nil {
		return fmt.Errorf("failed to delete queue: %w", err)
	}

	_, err = database.DB.Exec(`DELETE FROM guild_settings WHERE guild_id = ?`, guildID)
	if err != nil {
		return fmt.Errorf("failed to delete guild settings: %w", err)
	}

	InvalidateCache(guildID)
	guild.InvalidateCaches(guildID)
	logger.Debugf("All data deleted for guild: %s", guildID)
	return nil
}

func AddSongsBatch(guildID string, songs []*Song, position int) (int, error) {
	if len(songs) == 0 {
		return 0, nil
	}

	release := guild.AcquireLock(guildID)
	defer release()

	if err := requireQueue(guildID); err != nil {
		return 0, err
	}

	tx, err := database.DB.Begin()
	if err != nil {
		return 0, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	added, err := insertSongs(tx, guildID, songs, position)
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, fmt.Errorf("failed to commit transaction: %w", err)
	}

	InvalidateCache(guildID)
	return added, nil
}

func AddSong(guildID string, song *Song, position int) error {
	added, err := AddSongsBatch(guildID, []*Song{song}, position)
	if err != nil {
		return err
	}
	if added == 0 {
		return fmt.Errorf("%w: %s", ErrSongInQueue, song.title)
	}
	return nil
}

func insertSongs(tx *sql.Tx, guildID string, songs []*Song, position int) (int, error) {
	rows, err := tx.Query(`SELECT url FROM songs WHERE guild_id = ?`, guildID)
	if err != nil {
		return 0, fmt.Errorf("failed to check for duplicate: %w", err)
	}
	queued := make(map[string]struct{}, len(songs))
	for rows.Next() == true {
		var url string
		if err := rows.Scan(&url); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("failed to check for duplicate: %w", err)
		}
		queued[url] = struct{}{}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("failed to check for duplicate: %w", err)
	}

	fresh := make([]*Song, 0, len(songs))
	for _, song := range songs {
		if _, isQueued := queued[song.url]; isQueued == true {
			continue
		}
		queued[song.url] = struct{}{}
		fresh = append(fresh, song)
	}
	if len(fresh) == 0 {
		return 0, nil
	}

	position, err = reserveQueueSlots(tx, guildID, position, len(fresh))
	if err != nil {
		return 0, err
	}

	const maxSongsPerBatch = 66

	for batchStart := 0; batchStart < len(fresh); batchStart += maxSongsPerBatch {
		batch := fresh[batchStart:min(batchStart+maxSongsPerBatch, len(fresh))]

		query := `INSERT INTO songs (guild_id, url, title, duration, thumbnail, requested_by_id,
			requested_by_tag, queue_position, uploader, is_live, automix_overrides) VALUES ` +
			strings.TrimSuffix(strings.Repeat("(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?), ", len(batch)), ", ") // #nosec G202

		values := make([]interface{}, 0, len(batch)*11)
		for i, song := range batch {
			values = append(values,
				guildID, song.url, song.title, song.duration, song.thumbnail,
				song.requestedByID, song.requestedByTag, position+batchStart+i, song.uploader, boolToInt(song.isLive),
				EncodeOverrides(song.autoMixOverrides.values),
			)
		}

		if _, err = tx.Exec(query, values...); err != nil {
			return 0, fmt.Errorf("failed to batch insert songs (batch %d): %w", batchStart/maxSongsPerBatch+1, err)
		}
	}

	logger.Debugf("Added %d songs starting at position %d for guild: %s", len(fresh), position, guildID)
	return len(fresh), nil
}

func scanSongIDs(rows *sql.Rows) ([]int, error) {
	var songIDs []int
	for rows.Next() == true {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		songIDs = append(songIDs, id)
	}
	return songIDs, nil
}

func requireQueue(guildID string) error {
	var queueExists int
	err := database.DB.QueryRow(`SELECT 1 FROM queues WHERE guild_id = ? LIMIT 1`, guildID).Scan(&queueExists)
	if err == sql.ErrNoRows {
		return fmt.Errorf("queue does not exist for guild: %s", guildID)
	} else if err != nil {
		return fmt.Errorf("failed to check queue existence: %w", err)
	}
	return nil
}

func reserveQueueSlots(tx *sql.Tx, guildID string, position, width int) (int, error) {
	var count int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM songs WHERE guild_id = ?`, guildID).Scan(&count); err != nil {
		return 0, fmt.Errorf("failed to count songs: %w", err)
	}

	if position == -1 || position > count {
		position = count
	}

	if position < count {
		_, err := tx.Exec(
			`UPDATE songs SET queue_position = queue_position + ?
			 WHERE guild_id = ? AND queue_position >= ?`,
			width, guildID, position,
		)
		if err != nil {
			return 0, fmt.Errorf("failed to update positions: %w", err)
		}
	}
	return position, nil
}

func UpdateSongSeekTime(guildID string, songID int, seekTime int) error {
	release := guild.AcquireLock(guildID)
	defer release()

	_, err := database.DB.Exec(
		`UPDATE songs SET seek_time = ? WHERE guild_id = ? AND id = ?`,
		seekTime, guildID, songID,
	)
	if err != nil {
		return fmt.Errorf("failed to update seek time: %w", err)
	}

	InvalidateCache(guildID)
	logger.Debugf("Updated seek time to %dms for song %d in guild: %s", seekTime, songID, guildID)
	return nil
}

func RemoveFirstSong(guildID string) error {
	release := guild.AcquireLock(guildID)
	defer release()

	tx, err := database.DB.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	var songID int
	err = tx.QueryRow(
		`SELECT id FROM songs WHERE guild_id = ? ORDER BY queue_position ASC LIMIT 1`,
		guildID,
	).Scan(&songID)

	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to get first song: %w", err)
	}

	_, err = tx.Exec(`DELETE FROM songs WHERE id = ?`, songID)
	if err != nil {
		return fmt.Errorf("failed to delete song: %w", err)
	}

	_, err = tx.Exec(
		`UPDATE songs SET queue_position = queue_position - 1 WHERE guild_id = ?`,
		guildID,
	)
	if err != nil {
		return fmt.Errorf("failed to update positions: %w", err)
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	InvalidateCache(guildID)
	logger.Debugf("Removed first song for guild: %s", guildID)
	return nil
}

func RepeatFirstSong(guildID string, mode int) error {
	release := guild.AcquireLock(guildID)
	defer release()

	tx, err := database.DB.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	var songID int
	err = tx.QueryRow(
		`SELECT id FROM songs WHERE guild_id = ? ORDER BY queue_position ASC LIMIT 1`,
		guildID,
	).Scan(&songID)

	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to get first song: %w", err)
	}

	if mode == RepeatAll {
		_, err = tx.Exec(
			`UPDATE songs SET queue_position = CASE
				WHEN id = ? THEN (SELECT COUNT(*) FROM songs WHERE guild_id = ?) - 1
				ELSE queue_position - 1 END
			 WHERE guild_id = ?`,
			songID, guildID, guildID,
		)
		if err != nil {
			return fmt.Errorf("failed to update positions: %w", err)
		}
	}

	if _, err = tx.Exec(`UPDATE songs SET seek_time = 0 WHERE id = ?`, songID); err != nil {
		return fmt.Errorf("failed to update seek time: %w", err)
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	InvalidateCache(guildID)
	return nil
}

func RemoveSong(guildID string, position int) error {
	release := guild.AcquireLock(guildID)
	defer release()

	tx, err := database.DB.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	var songID int
	err = tx.QueryRow(
		`SELECT id FROM songs WHERE guild_id = ? AND queue_position = ?`,
		guildID, position,
	).Scan(&songID)

	if err != nil {
		return fmt.Errorf("failed to find song at position %d: %w", position, err)
	}

	_, err = tx.Exec(`DELETE FROM songs WHERE id = ?`, songID)
	if err != nil {
		return fmt.Errorf("failed to delete song: %w", err)
	}

	_, err = tx.Exec(
		`UPDATE songs SET queue_position = queue_position - 1
		 WHERE guild_id = ? AND queue_position > ?`,
		guildID, position,
	)
	if err != nil {
		return fmt.Errorf("failed to update positions: %w", err)
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	InvalidateCache(guildID)
	logger.Debugf("Removed song at position %d for guild: %s", position, guildID)
	return nil
}

func SkipToSong(guildID string, songID int) error {
	release := guild.AcquireLock(guildID)
	defer release()

	tx, err := database.DB.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	targetIndex, err := songPosition(tx, guildID, songID)
	if err != nil {
		return err
	}
	if targetIndex == 0 {
		return ErrSongIsCurrent
	}

	rows, err := tx.Query(
		`SELECT id FROM songs WHERE guild_id = ? AND queue_position < ? ORDER BY queue_position ASC`,
		guildID, targetIndex,
	)
	if err != nil {
		return fmt.Errorf("failed to query songs: %w", err)
	}
	defer rows.Close()

	songIDs, err := scanSongIDs(rows)
	if err != nil {
		return err
	}
	_ = rows.Close()

	if len(songIDs) == 0 {
		return nil
	}

	placeholders := make([]string, len(songIDs))
	args := make([]interface{}, len(songIDs))
	for i, id := range songIDs {
		placeholders[i] = "?"
		args[i] = id
	}

	query := fmt.Sprintf(`DELETE FROM songs WHERE id IN (%s)`, strings.Join(placeholders, ",")) // #nosec G201
	_, err = tx.Exec(query, args...)
	if err != nil {
		return fmt.Errorf("failed to delete songs: %w", err)
	}

	if err = reorderAfterRemoveTx(tx, guildID); err != nil {
		return fmt.Errorf("failed to reorder songs: %w", err)
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	InvalidateCache(guildID)
	logger.Debugf("Skipped to position %d for guild: %s", targetIndex, guildID)
	return nil
}

func RemoveSongsByIDs(guildID string, songIDs []int) error {
	if len(songIDs) == 0 {
		return nil
	}

	release := guild.AcquireLock(guildID)
	defer release()

	tx, err := database.DB.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	placeholders := make([]string, len(songIDs))
	args := make([]interface{}, len(songIDs)+1)
	args[0] = guildID

	for i, id := range songIDs {
		placeholders[i] = "?"
		args[i+1] = id
	}

	query := fmt.Sprintf(`DELETE FROM songs WHERE guild_id = ? AND id IN (%s)`, // #nosec G201
		strings.Join(placeholders, ","))

	result, err := tx.Exec(query, args...)
	if err != nil {
		return fmt.Errorf("failed to delete songs: %w", err)
	}

	rowsAffected, _ := result.RowsAffected()

	if err = reorderAfterRemoveTx(tx, guildID); err != nil {
		return fmt.Errorf("failed to reorder songs: %w", err)
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	InvalidateCache(guildID)
	logger.Debugf("Removed %d songs for guild: %s", rowsAffected, guildID)
	return nil
}

func reorderAfterRemoveTx(tx *sql.Tx, guildID string) error {

	rows, err := tx.Query(
		`SELECT id FROM songs WHERE guild_id = ? ORDER BY queue_position ASC`,
		guildID,
	)
	if err != nil {
		return err
	}
	defer rows.Close()

	songIDs, err := scanSongIDs(rows)
	if err != nil {
		return err
	}
	_ = rows.Close()

	for i, id := range songIDs {
		_, err := tx.Exec(
			`UPDATE songs SET queue_position = ? WHERE id = ?`,
			i, id,
		)
		if err != nil {
			return err
		}
	}

	return nil
}
