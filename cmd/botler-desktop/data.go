package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type httpServer struct {
	server *http.Server
	listen net.Listener
	base   string
}

func (s *httpServer) Close() {
	if s == nil {
		return
	}
	if s.server != nil {
		_ = s.server.Close()
	}
	if s.listen != nil {
		_ = s.listen.Close()
	}
}

var (
	dataGridStyle = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(18))
	dataCardStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(8), s.Radius(10),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Hover(s.Background(s.Palette.SurfaceHover), s.BorderColor(s.Palette.BorderStrong)))
	dataIconWrap = s.Of(s.Width(40), s.Height(40), s.Radius(10), s.Align(s.Center), s.Justify(s.Center),
		s.Background(s.Palette.SurfaceHover))
	dataPaneStyle = s.Of(s.Grow(1), s.MinHeight(0), s.MinWidth(0), s.Padding(0, 12, 12, 12))
	webViewStyle  = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Radius(10), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
)

const botlerHomeHideJS = `(function(){var old=document.getElementById('botler-desktop-hide');if(!old){var s=document.createElement('style');s.id='botler-desktop-hide';s.textContent='#botler-nav-host{display:none!important}';document.head&&document.head.appendChild(s);}var n=document.getElementById('botler-nav-host');if(n)n.style.display='none';})()`

func (a *desktopApp) prepareWebRules() {
	go func() {
		rules, err := mygo.CompileContentRules("botler-home", `[
			{"trigger":{"url-filter":".*","if-top-url":["^file://.*"]},"action":{"type":"css-display-none","selector":"#botler-nav-host"}},
			{"trigger":{"url-filter":".*","if-top-url":["^http://127\\.0\\.0\\.1:.*"]},"action":{"type":"css-display-none","selector":"#botler-nav-host"}}
		]`)
		if err != nil {
			return
		}
		a.win.Update(func() { a.webRules = rules })
	}()
}

func (a *desktopApp) dataView() {
	ui.Column().Key("page:data").Style(pageColumn, motionPage, pageEnter, pageExit).Children(func() {
		// The project library and each project are keyed pages of their own,
		// so opening a project from the grid or the sidebar, switching
		// between projects, and going back all use the same enter/exit
		// motion as the main navigation pages.
		ui.DynamicOn(func() string { return a.activeProject.Get() }, func(id string) {
			if id == "" {
				a.dataHomeView()
				return
			}
			a.projectView(id)
		})
	})
}

func (a *desktopApp) dataHomeView() {
	ui.Column().Key("data:home").Style(pageColumn, motionPage, pageEnter, pageExit).Children(func() {
		pageHeader("Data", func() string { return a.dataPageSubtitle() }, func() {
			iconButton(icons.refresh, "Reload projects", func() {
				if a.dataSourceBackend() {
					a.loadDataProjectsAsync()
					return
				}
				a.loadProjectsLocal()
				if a.projectError.Peek() == "" {
					a.showToastSuccess("Projects reloaded")
				}
			}).Disabled(func() bool {
				return a.dataLoading.Get() || (a.dataSourceBackend() && !a.isOnline())
			})
		})
		ui.Show(func() bool { return a.dataWaiting() }, func() {
			ui.ProgressBar(float32(-1)).Label("Data projects loading progress").
				Style(s.Width(s.Fill), s.Height(2), s.Radius(0), s.NoShrink(true), s.TextColor(tokens.Accent))
		})
		ui.Show(func() bool {
			return a.projectError.Get() != "" && len(a.projects.Get()) > 0 && !a.dataWaiting()
		}, func() {
			ui.Row().Style(bannerStyle).Children(func() {
				ui.Icon(icons.alert).Style(s.Width(15), s.Height(15), s.TextColor(tokens.Warning), s.NoShrink(true))
				ui.Text(a.projectError).Style(smallMutedStyle, s.Grow(1), s.MinWidth(0))
				ui.Button("Retry").OnClick(a.reloadDataProjects).Disabled(func() bool {
					return a.dataSourceBackend() && (!a.isOnline() || a.dataLoading.Get())
				})
				iconButtonSized(icons.close, "Dismiss data error", func() { a.projectError.Set("") }, iconBtnSm, iconGlyphSm)
			})
		})
		ui.Box().Style(pageBody).Children(func() {
			ui.Show(func() bool { return a.dataWaiting() }, func() {
				ui.Column().Style(pageBody).Children(dataLoadingState)
			}, func() {
				ui.Show(func() bool {
					return len(a.projects.Get()) == 0 && a.projectError.Get() != ""
				}, func() {
					ui.Column().Style(pageBody).Children(func() {
						emptyStateView(icons.folder, "Data projects could not be loaded", a.projectError, "Retry", a.reloadDataProjects)
					})
				}, func() {
					ui.Show(func() bool { return len(a.projects.Get()) == 0 }, func() {
						emptyStateView(icons.folder, "No botler-home projects found", func() string {
							if a.dataSourceBackend() {
								home := strings.TrimSpace(a.dataHomeDir.Get())
								if !a.dataHasProjectsFile.Get() {
									if home != "" {
										return "No projects.json in the backend's BOTLER_HOME_DIR (" + home + "). Create projects.json there, or set BOTLER_HOME_DIR on the backend."
									}
									return "No projects.json in the backend's BOTLER_HOME_DIR. Create projects.json there, or set BOTLER_HOME_DIR on the backend."
								}
								if home != "" {
									return "The backend's projects.json in " + home + " lists no projects."
								}
								return "The backend's projects.json lists no projects."
							}
							return "Set BOTLER_HOME_DIR in Settings or create projects.json in the local botler-home directory."
						}, "", nil)
					}, func() {
						ui.GridView(a.projects, func(item homeProject) string { return item.ID }, func(item homeProject, _ ui.ListRow) {
							lane := projectLane(item.ID)
							ui.Column().Style(dataCardStyle).Children(func() {
								ui.Box().Style(dataIconWrap, s.Background(lane.face)).Children(func() {
									if item.Icon != "" {
										ui.Text(item.Icon).Style(rem(20))
									} else {
										ui.Icon(icons.grid).Style(s.Width(20), s.Height(20), s.TextColor(lane.text))
									}
								})
								ui.Text(item.Name).Style(rem(15), s.FontWeight(s.Semibold), s.SingleLine(true))
								ui.Text(item.Desc).Style(smallMutedStyle, s.MaxLines(2))
								if item.URL != "" {
									ui.Text("Opens in browser").Style(smallFaintStyle)
								}
							})
						}).CellSize(240, 138).OnActivate(a.openProject).Style(dataGridStyle).Label("Data projects")
					})
				})
			})
		})
	})
}

// dataLoadingState is the centered spinner shown while the backend project
// library loads (or while the page waits for the backend connection).
func dataLoadingState() {
	ui.Column().Style(emptyStateStyle).Children(func() {
		ui.Spinner().Label("Loading data projects").Style(s.Width(28), s.Height(28), s.TextColor(tokens.Accent))
		ui.Text("Loading data projects…").Style(rem(15), s.FontWeight(s.Semibold), s.TextColor(tokens.Text))
	})
}

func (a *desktopApp) projectView(id string) {
	project, ok := a.projectByID(id)
	if !ok {
		ui.Column().Key("data:project-missing:"+id).Style(pageColumn, motionPage, pageEnter, pageExit).Children(func() {
			ui.Row().Style(pageHeaderStyle, s.NoShrink(true)).Children(func() {
				iconTextButton(icons.chevronLeft, "Back to Data", func() { a.activeProject.Set("") })
			})
			ui.Column().Style(pageBody).Children(func() {
				emptyStateView(icons.grid, "Project not found", "Choose another project from the Data page.", "Back to Data", func() {
					a.activeProject.Set("")
				})
			})
		})
		return
	}
	ui.Column().Key("data:project:"+id).Style(pageColumn, motionPage, pageEnter, pageExit).Children(func() {
		ui.Row().Style(pageHeaderStyle, s.NoShrink(true)).Children(func() {
			iconTextButton(icons.chevronLeft, "Back to Data", func() { a.activeProject.Set("") })
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				lane := projectLane(project.ID)
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					if project.Icon != "" {
						ui.Text(project.Icon)
					} else {
						ui.Icon(icons.grid).Style(s.Width(17), s.Height(17), s.TextColor(lane.text))
					}
					ui.Text(project.Name).Style(pageTitleStyle).Style(s.SingleLine(true))
				})
				ui.Text(project.Path).Style(smallMutedStyle).Style(s.SingleLine(true))
			})
			iconButton(icons.refresh, "Refresh project", func() {
				if a.webview != nil && a.webview.Page() != nil {
					a.projectLoading.Set(true)
					a.webview.Page().Reload()
				}
			})
			iconMenuButton(icons.more, "More project actions", func(menu *ui.Menu) {
				menu.Item("Open in system browser").OnClick(func() { a.openProjectExternally(project) })
			})
		})
		ui.Column().Style(dataPaneStyle).Children(func() {
			if a.webview != nil {
				ui.WebView(a.webview).Style(webViewStyle).Children(func() {
					ui.Show(a.projectLoading, projectLoadingOverlay)
				})
			} else {
				ui.Show(a.projectLoading, func() {
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(10)).Children(projectLoadingState)
				})
			}
		})
	})
}

// projectLoadingOverlay paints a centered loading state over the WebView
// while a project page is navigating.
func projectLoadingOverlay() {
	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Direction(s.Horizontal),
		s.Align(s.Center), s.Justify(s.Center), s.Background(tokens.Card)).Children(projectLoadingState)
}

func projectLoadingState() {
	ui.Column().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Spinner().Label("Loading project").Style(s.Width(28), s.Height(28), s.TextColor(tokens.Accent))
		ui.Text("Loading project…").Style(rem(15), s.FontWeight(s.Semibold), s.TextColor(tokens.Text))
	})
}

func (a *desktopApp) openProject(project homeProject) {
	if project.URL != "" {
		_ = mygo.Shell.OpenExternal(project.URL)
		return
	}
	if a.dataSourceBackend() {
		target, err := a.openProjectURL(project)
		if err != nil {
			a.projectError.Set("Cannot open project: " + err.Error())
			return
		}
		if err := a.ensureWebView(); err != nil {
			a.projectError.Set("Cannot create WebView: " + err.Error())
			return
		}
		a.projectError.Set("")
		a.activeProject.Set(project.ID)
		a.projectLoading.Set(true)
		if err := a.webview.Page().LoadURL(target); err != nil {
			a.projectLoading.Set(false)
			a.projectError.Set("WebView navigation failed: " + err.Error())
		}
		return
	}
	index := filepath.Join(a.profile.BotlerHomeDir, filepath.FromSlash(project.Path), "index.html")
	if _, err := os.Stat(index); err != nil {
		a.projectError.Set("Project page not found: " + index)
		return
	}
	if err := a.ensureWebView(); err != nil {
		a.projectError.Set("Cannot create WebView: " + err.Error())
		return
	}
	fileURL := (&url.URL{Scheme: "file", Path: index}).String()
	a.activeProject.Set(project.ID)
	a.projectLoading.Set(true)
	if err := a.webview.Page().LoadURL(fileURL); err != nil {
		a.openViaLoopback()
	}
}

func (a *desktopApp) openProjectExternally(project homeProject) {
	if project.URL != "" {
		_ = mygo.Shell.OpenExternal(project.URL)
		return
	}
	if a.dataSourceBackend() {
		target, err := a.openProjectURL(project)
		if err != nil {
			a.projectError.Set("Cannot open project: " + err.Error())
			return
		}
		_ = mygo.Shell.OpenExternal(target)
		return
	}
	index := filepath.Join(a.profile.BotlerHomeDir, filepath.FromSlash(project.Path), "index.html")
	_ = mygo.Shell.OpenPath(index)
}

func (a *desktopApp) ensureWebView() error {
	if a.webview != nil {
		return nil
	}
	opts := mygo.WebViewOptions{}
	if a.webRules != nil {
		opts.Page.ContentRules = []*mygo.ContentRules{a.webRules}
	}
	view, err := a.win.NewWebView(opts)
	if err != nil {
		return err
	}
	view.Page().OnWillNavigate(func(*mygo.NavigateEvent) {
		a.postMain(func() { a.projectLoading.Set(true) })
	})
	view.Page().OnDidFinishLoad(func() {
		_, _ = view.Page().Eval(botlerHomeHideJS)
		a.postMain(func() { a.projectLoading.Set(false) })
	})
	view.Page().OnDidFailLoad(func(loadErr *mygo.LoadError) {
		a.postMain(func() { a.projectLoading.Set(false) })
		if strings.HasPrefix(loadErr.URL, "file://") {
			a.postMain(a.openViaLoopback)
		}
	})
	a.webview = view
	return nil
}

func (a *desktopApp) openViaLoopback() {
	project, ok := a.projectByID(a.activeProject.Peek())
	if !ok {
		return
	}
	if a.webServer == nil {
		server, err := startStaticFileServer(a.profile.BotlerHomeDir)
		if err != nil {
			a.projectError.Set("File fallback server failed: " + err.Error())
			return
		}
		a.webServer = server
	}
	projectPath := strings.TrimSuffix(strings.TrimPrefix(filepath.ToSlash(project.Path), "/"), "/")
	target := a.webServer.base + "/" + projectPath + "/index.html"
	a.projectLoading.Set(true)
	if err := a.webview.Page().LoadURL(target); err != nil {
		a.projectLoading.Set(false)
		a.projectError.Set("WebView navigation failed: " + err.Error())
	}
}

func startStaticFileServer(root string) (*httpServer, error) {
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		if err == nil {
			err = errors.New("not a directory")
		}
		return nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		_ = listener.Close()
		return nil, err
	}
	prefix := "/" + hex.EncodeToString(token[:])
	mux := http.NewServeMux()
	mux.Handle(prefix+"/", http.StripPrefix(prefix, http.FileServer(http.Dir(root))))
	server := &http.Server{
		Handler: mux,
	}
	instance := &httpServer{
		server: server,
		listen: listener,
		base:   "http://" + listener.Addr().String() + prefix,
	}
	go func() {
		err := server.Serve(listener)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, "[botler-desktop] static file server:", err)
		}
	}()
	return instance, nil
}
