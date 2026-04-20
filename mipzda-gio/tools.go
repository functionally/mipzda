//go:build tools

package main

// This file pins build-time tool dependencies so go.mod tracks them.
// The tools build tag excludes it from regular compilation.
import _ "gioui.org/cmd/gogio"
