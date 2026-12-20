package settings

import (
	"errors"
	"fmt"

	"noraegaori/internal/config"
	"noraegaori/internal/messages"
)

func panelStrings(guildID string) *messages.SettingsPanelMessages {
	return &messages.T(guildID).SettingsPanel
}

func labelOr(labels map[string]string, key string) string {
	if label, ok := labels[key]; ok == true && label != "" {
		return label
	}
	return key
}

func settingLabel(guildID, key string) string {
	return labelOr(panelStrings(guildID).Labels, key)
}

func settingHint(guildID, key string) string {
	return panelStrings(guildID).Hints[key]
}

func categoryLabel(guildID, category string) string {
	return labelOr(panelStrings(guildID).Categories, category)
}

func defaultFor(spec *settingSpec) string {
	cfg := config.GetConfig()
	if cfg == nil {
		return ""
	}
	switch spec.key {
	case "prefix":
		return cfg.Prefix
	case "language":
		return cfg.Language
	default:
		return ""
	}
}

type settingValue struct {
	raw string
	ok  bool
}

type panelView struct {
	guildID  string
	category string
	isAdmin  bool
	specs    []*settingSpec
	values   map[string]settingValue
}

func newPanelView(guildID, category string, isAdmin bool) *panelView {
	specs := specsInCategory(category, isAdmin)
	values := make(map[string]settingValue, len(specs))
	for _, spec := range specs {
		raw, ok := currentValue(guildID, spec)
		values[spec.key] = settingValue{raw: raw, ok: ok}
	}

	return &panelView{
		guildID:  guildID,
		category: category,
		isAdmin:  isAdmin,
		specs:    specs,
		values:   values,
	}
}

func (view *panelView) displayValue(spec *settingSpec) string {
	value := view.values[spec.key]
	if value.ok == false {
		return panelStrings(view.guildID).ReadFailed
	}

	return formatSettingValue(view.guildID, spec, value.raw)
}

func formatSettingValue(guildID string, spec *settingSpec, raw string) string {
	switch spec.kind {
	case settingToggle:
		return toggleDisplay(guildID, raw)
	case settingText, settingChoice:
		if raw == "" {
			return fmt.Sprintf(panelStrings(guildID).DefaultValue, defaultFor(spec))
		}
		if spec.formatValue != nil {
			return spec.formatValue(guildID, raw)
		}
		return raw
	default:
		return raw
	}
}

func toggleDisplay(guildID, value string) string {
	settings := &messages.T(guildID).Settings
	if value == valueOn {
		return settings.StatusOn
	}
	return settings.StatusOff
}

func repeatDisplay(guildID, value string) string {
	panel := panelStrings(guildID)
	switch value {
	case valueRepeatAll:
		return panel.RepeatAll
	case valueRepeatSingle:
		return panel.RepeatSingle
	default:
		return panel.RepeatOff
	}
}

func validationMessage(guildID string, spec *settingSpec, err error) string {
	panel := panelStrings(guildID)
	label := settingLabel(guildID, spec.key)

	switch {
	case errors.Is(err, errNotNumber) == true:
		return fmt.Sprintf(panel.NotNumber, label)
	case errors.Is(err, errNotInteger) == true:
		return fmt.Sprintf(panel.NotInteger, label)
	case errors.Is(err, errOutOfRange) == true:
		return fmt.Sprintf(panel.OutOfRange, label, formatFloat(spec.min), formatFloat(spec.max))
	case errors.Is(err, errTooLong) == true:
		return fmt.Sprintf(panel.TooLong, label, int(spec.max))
	default:
		return fmt.Sprintf(panel.SaveFailed, label, err)
	}
}
