//go:build js && wasm

package main

import (
	"net/url"
	"syscall/js"
	"time"
)

// The page calls smologdbFetch(url) where it would fetch from the router; see ui/src/app/demo.ts.
func main() {
	js.Global().Set("smologdbFetch", js.FuncOf(func(_ js.Value, args []js.Value) any {
		u, err := url.Parse(args[0].String())
		if err != nil {
			return map[string]any{"status": 400, "body": err.Error()}
		}
		status, body := serve(u, time.Now().UnixNano())
		return map[string]any{"status": status, "body": body}
	}))
	select {} // keep the engine running for the page's lifetime
}
