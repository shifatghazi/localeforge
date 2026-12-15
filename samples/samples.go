// Package samples embeds the sample glossary and localization files so a
// fresh deployment can seed a demo without any files on disk.
package samples

import _ "embed"

var (
	//go:embed glossary.json
	Glossary []byte

	//go:embed vehicle_ui_de.ts
	VehicleUIDE []byte

	//go:embed release_notes_fr.xlf
	ReleaseNotesFR []byte
)
