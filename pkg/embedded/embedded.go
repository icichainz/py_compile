// Package embedded contains embedded resources for PyCompile
package embedded

import (
	_ "embed"
)

// GetPipPy contains the get-pip.py script for bootstrapping pip
// This is embedded at compile time to avoid network dependency during builds
//
//go:embed get-pip.py
var GetPipPy []byte
