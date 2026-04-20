//go:build tools

// This file exists solely to anchor golang.org/x/mobile in go.mod so that
// go mod tidy does not remove it.  gomobile bind generates wrapper code that
// imports golang.org/x/mobile/bind/seq, and that generated code is compiled
// in the context of this module, so the module must declare the dependency.
package mipzda

import _ "golang.org/x/mobile/geom"
