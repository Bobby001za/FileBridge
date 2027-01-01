package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"github.com/ncruces/zenity"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"filebridge/engine"
)

const windowTitle = "Space Bridge Link"

var (
	user32            = windows.NewLazySystemDLL("user32.dll")
	procFindWindow    = user32.NewProc("FindWindowW")
	procShowWindow    = user32.NewProc("ShowWindow")
	procSetForeground = user32.NewProc("SetForegroundWindow")
	procFlashWindow   = user32.NewProc("FlashWindowEx")
	procGetForeground = user32.NewProc("GetForegroundWindow")
	procDwmSetAttr    = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
	hwnd              uintptr
)

// frame colours the title bar like the top of the sky in the page below it.
// Windows versions that don't know an attribute ignore it.
func frame(dark bool) {
	if hwnd == 0 || procDwmSetAttr.Find() != nil {
		return
	}
	on, caption, text := uint32(0), uint32(0x00c1763f), uint32(0x00ffffff) // 0x00bbggrr
	if dark {
		on, caption, text = 1, 0x001a0e07, 0x00faf5f1
	}
	for _, a := range []struct {
		id  uintptr
		val *uint32
	}{{20, &on}, {35, &caption}, {36, &text}} { // immersive dark mode, caption colour, caption text
		procDwmSetAttr.Call(hwnd, a.id, uintptr(unsafe.Pointer(a.val)), 4)
	}
}

func systemDark() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && v == 0
}

func fatal(msg string) {
	zenity.Error(msg, zenity.Title(windowTitle))
	os.Exit(1)
}

// firstInstance brings an already running window to the front instead of
// starting a second copy.
func firstInstance() bool {
	name, _ := windows.UTF16PtrFromString("Local\\FileBridge.SingleInstance")
	_, err := windows.CreateMutex(nil, false, name)
	if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return true
	}
	for _, t := range []string{windowTitle, "FileBridge"} { // the second is the app's name before 1.2
		title, _ := windows.UTF16PtrFromString(t)
		if h, _, _ := procFindWindow.Call(0, uintptr(unsafe.Pointer(title))); h != 0 {
			procShowWindow.Call(h, 9) // SW_RESTORE
			procSetForeground.Call(h)
			break
		}
	}
	return false
}

type flashInfo struct {
	size    uint32
	hwnd    uintptr
	flags   uint32
	count   uint32
	timeout uint32
}

func desktopHooks() engine.Hooks {
	return engine.Hooks{
		Frame: frame,
		Notify: func(title, text string) { // flash the taskbar button until the window is opened
			if h, _, _ := procGetForeground.Call(); hwnd == 0 || h == hwnd {
				return
			}
			f := flashInfo{hwnd: hwnd, flags: 3 | 12}
			f.size = uint32(unsafe.Sizeof(f))
			procFlashWindow.Call(uintptr(unsafe.Pointer(&f)))
		},
		PickFiles: func(folder bool) ([]string, error) {
			var ps []string
			var err error
			if folder {
				ps, err = zenity.SelectFileMultiple(zenity.Title("Choose folders to send"), zenity.Directory(), zenity.Attach(hwnd))
			} else {
				ps, err = zenity.SelectFileMultiple(zenity.Title("Choose files to send"), zenity.Attach(hwnd))
			}
			if errors.Is(err, zenity.ErrCanceled) {
				return nil, nil
			}
			return ps, err
		},
		Open: func(p string) error {
			if _, err := os.Stat(p); err != nil {
				return errors.New("This file isn't there any more.")
			}
			f, _ := windows.UTF16PtrFromString(p)
			verb, _ := windows.UTF16PtrFromString("open")
			if windows.ShellExecute(0, verb, f, nil, nil, windows.SW_SHOWNORMAL) != nil {
				return errors.New("Windows has no app to open this file.")
			}
			return nil
		},
		Reveal: func(p string) error {
			p = filepath.Clean(p)
			i, err := os.Stat(p)
			if err != nil {
				return errors.New("This file isn't there any more.")
			}
			line := `explorer.exe /select,"` + p + `"`
			if i.IsDir() {
				line = `explorer.exe "` + p + `"`
			}
			c := exec.Command("explorer.exe")
			c.SysProcAttr = &syscall.SysProcAttr{CmdLine: line}
			return c.Start()
		},
	}
}

func runWindow(e *engine.Engine, url, dataDir string) {
	if v, err := webviewloader.GetInstalledVersion(); err == nil && v != "" {
		theme := e.Snapshot().Self.Theme
		dark := theme == "dark" || theme == "" && systemDark()
		sky := "FF7FA8D8" // shown until the page appears, instead of a white flash
		if dark {
			sky = "FF070E1A"
		}
		os.Setenv("WEBVIEW2_DEFAULT_BACKGROUND_COLOR", sky)
		w := webview2.NewWithOptions(webview2.WebViewOptions{
			DataPath:  filepath.Join(dataDir, "webview"),
			AutoFocus: true,
			WindowOptions: webview2.WindowOptions{
				Title: windowTitle, Width: 1240, Height: 780, IconId: 1, Center: true,
			},
		})
		if w != nil {
			hwnd = uintptr(w.Window())
			frame(dark)
			w.SetSize(560, 480, webview2.HintMin)
			w.Navigate(url)
			w.Run()
			return
		}
	}
	// No WebView2 on this PC: use the default browser, and quit once its tab is closed.
	u, _ := windows.UTF16PtrFromString(url)
	windows.ShellExecute(0, nil, u, nil, nil, windows.SW_SHOWNORMAL)
	time.Sleep(time.Minute)
	for e.UIAttached(20*time.Second) || e.Busy() {
		time.Sleep(5 * time.Second)
	}
}
