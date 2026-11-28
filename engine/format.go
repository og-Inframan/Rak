package engine

import _ "embed" // FORMAT.md

// Format is FORMAT.md, the whole app.yaml reference a builder writes an
// app's backend from: what `rak-engine tools` answers at GET /v1/format and
// `rak-engine format` prints. format_test.go holds every yaml block in it
// to the engine's check.
//
//go:embed FORMAT.md
var Format string
