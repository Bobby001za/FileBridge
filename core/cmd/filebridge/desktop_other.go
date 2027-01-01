//go:build !windows

package main

import (
	"fmt"
	"log"

	"filebridge/engine"
)

func fatal(msg string)           { log.Fatal(msg) }
func firstInstance() bool        { return true }
func desktopHooks() engine.Hooks { return engine.Hooks{} }
func runWindow(_ *engine.Engine, url, _ string) {
	fmt.Println("Open", url)
	select {}
}
