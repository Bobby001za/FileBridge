// FileBridge moves files between a Windows PC and an Android phone over the
// local network and shows what is using the space on each.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"filebridge/engine"
	"filebridge/ui"
)

func main() {
	home, err := os.UserConfigDir()
	if err != nil {
		home = "."
	}
	host, _ := os.Hostname()
	opt := engine.Options{Platform: runtime.GOOS}
	flag.StringVar(&opt.DataDir, "data", filepath.Join(home, "FileBridge"), "folder for settings")
	flag.StringVar(&opt.SaveDir, "save", "", "folder for received files")
	flag.StringVar(&opt.Name, "name", host, "device name")
	flag.IntVar(&opt.Port, "port", 0, "port for other devices")
	flag.IntVar(&opt.UDPPort, "udp", 0, "discovery port")
	uiPort := flag.Int("ui-port", 0, "port for the local interface")
	headless := flag.Bool("headless", false, "don't open a window")
	android := flag.Bool("android", false, "run as the engine of the Android app")
	flag.Parse()

	if opt.SaveDir == "" {
		opt.SaveDir = engine.DefaultSaveDir()
	}
	opt.Token = os.Getenv("FILEBRIDGE_TOKEN")
	if *android {
		opt.Platform = "android"
		if err := json.Unmarshal([]byte(os.Getenv("FILEBRIDGE_ROOTS")), &opt.Roots); err != nil {
			log.Printf("roots: %v", err)
		}
		opt.Hooks = androidHooks()
		// The app holds our stdin; when it goes away, so do we.
		go func() {
			b := make([]byte, 64)
			for {
				if _, err := os.Stdin.Read(b); err != nil {
					os.Exit(0)
				}
			}
		}()
	} else if !*headless {
		if !firstInstance() {
			return
		}
	}
	if !*android {
		opt.Hooks = desktopHooks()
	}

	e, err := engine.New(opt)
	if err != nil {
		fatal("Space Bridge Link can't start: " + err.Error())
	}
	if err := e.Start(); err != nil {
		fatal("Space Bridge Link can't use the network: " + err.Error())
	}
	url, err := e.ServeUI(ui.Files, *uiPort)
	if err != nil {
		fatal("Space Bridge Link can't start its interface: " + err.Error())
	}
	if *android || *headless {
		say("READY", url)
		select {}
	}
	runWindow(e, url, opt.DataDir)
}

var sayMu sync.Mutex

// say sends one line to the Android shell.
func say(parts ...string) {
	for i := range parts {
		parts[i] = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(parts[i])
	}
	sayMu.Lock()
	defer sayMu.Unlock()
	fmt.Println(strings.Join(parts, "\t"))
}

func androidHooks() engine.Hooks {
	return engine.Hooks{
		FileSaved: func(p string) { say("SAVED", p) },
		Notify:    func(title, text string) { say("NOTIFY", title, text) },
		Busy:      func(b bool) { say("BUSY", fmt.Sprint(b)) },
		Open:      func(p string) error { say("OPEN", p); return nil },
	}
}
