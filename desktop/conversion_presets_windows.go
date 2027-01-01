package main

import "doctrans/desktop/internal/core"

func (a *App) ConversionPresets() (core.PresetShelf, error) { return core.ConversionPresets(a.dir) }

func (a *App) ChangeConversionPreset(action, revision string, preset core.ConversionPreset) (core.PresetShelf, error) {
	return core.ChangeConversionPreset(a.dir, action, revision, preset)
}
