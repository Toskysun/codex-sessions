//go:build windows

package main

import (
	_ "embed"
	"fmt"
	"log"
	"log/slog"
	"path/filepath"
	"sync"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"golang.org/x/sys/windows"
)

//go:embed internal/web/assets/app-icon.png
var desktopIcon []byte

// The same native desktop host as magpie, without external browser chrome.
func runDesktop(address, dataDir string, wait func()) error {
	app := application.New(application.Options{
		Name: "Codex Sessions", Description: "Codex local session manager",
		Icon:       desktopIcon,
		Logger:     slog.New(slog.NewTextHandler(log.Writer(), &slog.HandlerOptions{Level: slog.LevelWarn})),
		Windows:    application.WindowsOptions{WebviewUserDataPath: filepath.Join(dataDir, "webview"), AdditionalBrowserArgs: desktopDebugArgs()},
		OnShutdown: wait,
	})
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "main", Title: "Codex Sessions", URL: address,
		Width: 1180, Height: 760, MinWidth: 400, MinHeight: 300, Hidden: true,
		BackgroundColour: application.NewRGB(244, 244, 246),
	})
	var placed sync.Once
	window.OnWindowEvent(events.Windows.WebViewNavigationCompleted, func(*application.WindowEvent) {
		placed.Do(func() {
			application.InvokeAsync(func() {
				width, height := desktopSize(0, 0)
				if screen, err := window.GetScreen(); err == nil && screen != nil {
					width, height = desktopSize(screen.WorkArea.Width, screen.WorkArea.Height)
				}
				window.SetMinSize(min(800, width), min(480, height))
				window.SetSize(width, height)
				window.Center()
				window.Show()
			})
		})
	})
	return app.Run()
}

func showError(err error) {
	title, _ := windows.UTF16PtrFromString("Codex Sessions")
	message, _ := windows.UTF16PtrFromString(fmt.Sprint(err))
	windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(message)), uintptr(unsafe.Pointer(title)), 0x10)
}
