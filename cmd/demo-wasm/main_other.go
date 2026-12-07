//go:build !(js && wasm)

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "demo-wasm runs in a browser: build it with make demo-wasm")
	os.Exit(2)
}
