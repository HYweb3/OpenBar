//go:build !signalbot

// Command candle is a candlestick chart of Binance's spot markets.
package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	_ "time/tzdata" // the zones the settings offer, on machines without Go

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans" // MyGo's own controls and menus in Chinese
	_ "github.com/egoist/mygo/locales/zh-Hant"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
	"candle/secret"
)

func main() {
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	hideAppFiles()
	file := settingsPath()
	if file != "" {
		if vault = secret.System(filepath.Dir(file)); onDevice {
			vault = secret.Memoize(deviceSecrets{})
		}
	}
	// MyGo's updater asks GitHub with http.DefaultClient: the proxy for it too.
	http.DefaultTransport.(*http.Transport).Proxy = market.Proxy
	tr := http.DefaultTransport.(*http.Transport).Clone()
	bin := market.Binance{HTTP: &http.Client{Transport: tr, Timeout: 30 * time.Second}}
	var win *mygo.Window
	set := loadSettings(file)
	applyTheme(set.Chart.Theme)
	// Goroutines can post before WhenReady below has made win (seen on
	// Windows); WhenReady queues them until then and runs them after it.
	a := newApplication(set, file, bin, func(fn func()) {
		mygo.App.WhenReady(func() { win.Update(fn) })
	})
	a.postModel = mygo.App.WhenReady
	a.applyProxy()
	a.east.MinuteHistory = true
	a.upd = myGoUpdates()
	a.icons.dir = iconDir()
	a.notifyDesktop = func(title, body string) {
		mygo.NewNotification(mygo.NotificationOptions{Title: title, Body: body}).Show()
	}
	a.alertSound, a.sendMail = newAlertSound(), sendMail
	a.haptic = mygo.Haptics.Medium
	a.openOS = openWindow
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { a.quitting = true })
	if onDevice { // the system ends the app in the background without shutdown
		mygo.App.OnDidResignActive(func() { saveSettings(a.file, a.current()) })
	}
	a.openBrowser = mygo.Shell.OpenExternal
	a.toFront = func() {
		if win != nil {
			win.Show()
			win.Focus()
		}
	}
	a.syncer.client, a.syncer.hasGoogle = googleClientHere()
	mygo.App.OnOpenURL(func(raw string) { mygo.App.WhenReady(func() { a.googleBack(raw) }) })
	a.copyText = mygo.Clipboard.WriteText
	a.copyImage = mygo.Clipboard.WriteImage
	// save writes data where the user chooses, and says where: "" when canceled.
	save := func(title, name string, data []byte, filters ...mygo.FileFilter) (string, error) {
		if a.mobile { // Dialog.Save there only names a temporary file, out of the user's reach
			dir, err := os.MkdirTemp("", "export")
			if err != nil {
				return "", err
			}
			defer os.RemoveAll(dir)
			name = strings.ReplaceAll(name, "/", "_") // as an account's name may have
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, data, 0o644); err != nil {
				return "", err
			}
			if to, err := mygo.Dialog.SaveCopy(path, name); err != nil || to == "" {
				return "", err
			}
			return name, nil
		}
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: win, Title: title, DefaultPath: name, Filters: filters})
		if err != nil || path == "" {
			return "", err
		}
		return path, os.WriteFile(path, data, 0o644)
	}
	a.saveImage = func(name string, data []byte) (string, error) {
		return save(lang.T("保存图表图片"), name, data, mygo.FileFilter{Name: "PNG", Extensions: []string{"png"}})
	}
	a.saveCSV = func(name string, data []byte) (string, error) {
		return save(lang.T("导出 CSV 数据"), name, data, mygo.FileFilter{Name: "CSV", Extensions: []string{"csv"}})
	}
	a.openCSV = func() ([]byte, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: lang.T("导入策略参数"), Filters: []mygo.FileFilter{{Name: "CSV", Extensions: []string{"csv"}}}})
		if err != nil || len(paths) == 0 {
			return nil, err
		}
		return os.ReadFile(paths[0])
	}
	a.saveXLSX = func(name string, data []byte) (string, error) {
		return save(lang.T("导出 Excel 文件"), name, data, mygo.FileFilter{Name: "Excel", Extensions: []string{"xlsx"}})
	}
	jsonFiles := []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}}
	a.syncer.saveFile = func(name string, data []byte) (string, error) {
		return save(lang.T("导出配置"), name, data, jsonFiles...)
	}
	a.syncer.openFile = func() ([]byte, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: lang.T("导入配置"), Filters: jsonFiles})
		if err != nil || len(paths) == 0 {
			return nil, err
		}
		return os.ReadFile(paths[0])
	}
	a.sharing.saveFile = func(name string, data []byte) (string, error) {
		return save(lang.T("导出快照文件"), name, data, jsonFiles...)
	}
	a.sharing.openFile = func() ([]byte, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: lang.T("导入快照文件"), Filters: jsonFiles})
		if err != nil || len(paths) == 0 {
			return nil, err
		}
		return os.ReadFile(paths[0])
	}
	a.openTickers = func() ([]byte, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: lang.T("从文件导入品种"), Filters: []mygo.FileFilter{{Name: lang.T("文本文件"), Extensions: []string{"txt", "csv"}}}})
		if err != nil || len(paths) == 0 {
			return nil, err
		}
		return os.ReadFile(paths[0])
	}
	a.syncer.pickDir = func() (string, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: lang.T("选择同步文件夹"), Directory: true, CreateDirectories: true})
		if err != nil || len(paths) == 0 {
			return "", err
		}
		return paths[0], nil
	}
	// English for those who read no Chinese; Traditional Chinese readers
	// get OpenBar's Simplified, and MyGo's own controls in Traditional.
	mygo.App.SetLanguages("en", "zh-Hans", "zh-Hant", "es")
	// Arabic turns the windows right to left, so MyGo is told of it only once
	// it is chosen: a system in Arabic would else mirror them in English.
	speak := func(tag string) {
		if tag == "ar" {
			mygo.App.SetLanguages("en", "zh-Hans", "zh-Hant", "es", "ar")
		}
	}
	// Spanish has English among it still: for those who choose it, not for
	// every system in Spanish.
	show := func(tag string) {
		if mygo.App.ChosenLocale() == "" && tag == "es" {
			tag = "en"
		}
		lang.Set(tag)
	}
	a.lang = language{chosen: mygo.App.ChosenLocale, choose: func(tag string) { speak(tag); mygo.App.SetLocale(tag) }}
	mygo.App.OnLocaleChanged(func(tag string) {
		show(tag)
		a.publishUI()
		a.setMenu()
	})
	mygo.App.OnSecondInstance(func([]string, string) {
		if win != nil {
			win.Show()
			win.Restore()
			win.Focus()
		}
	})
	mygo.App.WhenReady(func() {
		speak(mygo.App.ChosenLocale())
		show(mygo.App.Locale())
		a.setMenu()
		win = mygo.NewWindow(mygo.WindowOptions{
			Title: "OpenBar", Width: 1320, Height: 820, MinWidth: 960, MinHeight: 560, StateKey: "main",
			TitleBarStyle: mygo.TitleBarHidden, TitleBarHeight: tabBarHeight,
			TrafficLightPosition: &mygo.Point{X: 13, Y: trafficLightY},
			Content:              ui.View(a.render),
		})
		a.mainWindow().os = win
		win.OnFocus(func() { a.activate(a.mainWindow()) })
		win.OnClosed(func() { // the others go with it, and come back with it
			a.quitting = true
			a.shutdown()
			for _, w := range a.windows[1:] {
				w.os.Destroy()
			}
			for _, p := range a.panels {
				p.os.Destroy()
			}
		})
		a.start()
		watchIsland(func(side islandSide) { a.post(func() { a.island = side; a.publishUI() }) })
	})
	if err := mygo.App.Run(); err != nil {
		os.Exit(1)
	}
}

// openWindow opens a window beside the main one, where it was last.
func openWindow(o osWindowOptions) osWindow {
	win := mygo.NewWindow(mygo.WindowOptions{
		Title: o.title, Width: o.width, Height: o.height, MinWidth: 360, MinHeight: 320, StateKey: o.key,
		TitleBarStyle: mygo.TitleBarHidden, TitleBarHeight: tabBarHeight,
		TrafficLightPosition: &mygo.Point{X: 13, Y: trafficLightY},
		Content:              ui.View(o.view),
	})
	win.OnFocus(o.focused)
	win.OnClose(func(e *mygo.CloseEvent) {
		if !o.mayClose() {
			e.PreventDefault()
		}
	})
	win.OnClosed(o.closed)
	return win
}
