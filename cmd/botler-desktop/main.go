package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/crossoverJie/botler-agent/internal/desktophelper"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	if len(os.Args) >= 3 && os.Args[1] == "desktop-helper" && os.Args[2] == "run" {
		if err := runEmbeddedHelper(); err != nil {
			fmt.Fprintln(os.Stderr, "❌ "+err.Error())
			os.Exit(1)
		}
		return
	}

	profile, err := desktopclient.LoadProfile()
	if err != nil {
		log.Printf("[desktop] load profile failed, using defaults: %v", err)
		profile = desktopclient.DefaultProfile()
	}
	app := newDesktopApp(profile)
	mygo.App.WhenReady(func() {
		// Before the first window: Windows and Linux windows take the app
		// icon when they are created.
		if err := applyAppIcon(); err != nil {
			log.Printf("[desktop] set app icon failed: %v", err)
		}
		app.win = mygo.NewWindow(mygo.WindowOptions{
			Title:         "Botler",
			Width:         profile.WindowWidth,
			Height:        profile.WindowHeight,
			MinWidth:      920,
			MinHeight:     600,
			TitleBarStyle: mygo.TitleBarHiddenInset,
			Content:       ui.View(app.view),
		})
		app.win.OnResize(func() {
			if app.win == nil || app.win.IsDestroyed() {
				return
			}
			width, height := app.win.Size()
			if width > 0 && height > 0 {
				app.profile.WindowWidth = width
				app.profile.WindowHeight = height
			}
		})
		app.win.OnClosed(func() {
			if app.win != nil && !app.win.IsDestroyed() {
				if width, height := app.win.Size(); width > 0 && height > 0 {
					app.profile.WindowWidth = width
					app.profile.WindowHeight = height
				}
			}
			_ = desktopclient.SaveProfile(app.profile)
		})
		app.win.OnClose(func(e *mygo.CloseEvent) {
			if !e.Quitting {
				e.PreventDefault()
				app.win.Hide()
			}
		})
		mygo.App.OnWindowAllClosed(func() {})
		mygo.App.OnActivate(func(hasVisible bool) {
			if !hasVisible {
				app.showMainWindow()
			}
		})
		app.installMenu()
		app.prepareWebRules()
		app.bootstrap()
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		app.shutdown()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func (a *desktopApp) installMenu() {
	mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu},
		{Role: mygo.RoleEditMenu},
		{Label: "Botler", Submenu: []*mygo.MenuItem{
			{Label: "Settings…", Accelerator: "CmdOrCtrl+,", Click: func(*mygo.MenuItem, *mygo.Window) { a.openSettings() }},
			{Label: "Run Agent", Accelerator: "CmdOrCtrl+Shift+A", Click: func(*mygo.MenuItem, *mygo.Window) { a.runLocalAgent() }},
			{Label: "Reconnect", Click: func(*mygo.MenuItem, *mygo.Window) { a.retryConnection() }},
			mygo.Separator(),
			{Role: mygo.RoleQuit},
		}},
		{Role: mygo.RoleViewMenu},
		{Role: mygo.RoleWindowMenu},
	}))
}

func (a *desktopApp) openSettings() {
	if a.settingsWin != nil && !a.settingsWin.IsDestroyed() {
		a.settingsWin.Show()
		a.settingsWin.Focus()
		return
	}
	a.settingsWin = mygo.NewWindow(mygo.WindowOptions{
		Title:         "Botler Settings",
		Width:         820,
		Height:        660,
		MinWidth:      680,
		MinHeight:     500,
		TitleBarStyle: mygo.TitleBarHiddenInset,
		Content:       ui.View(a.settingsView),
	})
	a.settingsWin.OnClosed(func() { a.settingsWin = nil })
}

func (a *desktopApp) shutdown() {
	if a.profile.BackendRole == desktopclient.BackendRoleApp {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_, _ = desktophelper.StopAt(ctx, a.profile.RuntimeFile)
		cancel()
	}
	a.cancel()
	if a.terminal != nil && a.terminal.term != nil {
		_ = a.terminal.term.Close()
	}
	if a.webServer != nil {
		a.webServer.Close()
		a.webServer = nil
	}
	if a.remote != nil {
		a.remote.Close()
		a.remote = nil
	}
	_ = os.Stdout.Sync()
}

func (a *desktopApp) showMainWindow() {
	if a.win != nil && !a.win.IsDestroyed() {
		a.win.Show()
		a.win.Focus()
	}
}
