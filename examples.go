// Package nbconnect embeds the example files shipped at the repository root.
package nbconnect

import _ "embed"

//go:embed config.example.yaml
var ExampleConfig []byte

//go:embed credentials.example.yaml
var ExampleCredentials []byte
