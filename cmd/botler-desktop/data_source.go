package main

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
)

// dataSourceBackend reports whether the Data page reads the connected
// backend's BOTLER_HOME_DIR instead of this computer's.
func (a *desktopApp) dataSourceBackend() bool {
	return desktopclient.NormalizeDataHomeSource(a.sfDataHomeSource.Get()) == desktopclient.DataHomeBackend
}

// dataWaiting is true while the backend data library is loading or while
// the backend is not connected yet.
func (a *desktopApp) dataWaiting() bool {
	return a.dataSourceBackend() && (a.dataLoading.Get() || !a.isOnline())
}

// dataPageSubtitle names the active data source and its effective directory.
func (a *desktopApp) dataPageSubtitle() string {
	if a.dataSourceBackend() {
		if home := strings.TrimSpace(a.dataHomeDir.Get()); home != "" {
			return "Backend · " + home
		}
		return "Backend"
	}
	return "This computer · " + desktopclient.ExpandPath(a.sfHomeDir.Get())
}

// reloadDataProjects reloads the Data project library from the active source.
func (a *desktopApp) reloadDataProjects() {
	if a.dataSourceBackend() {
		a.loadDataProjectsAsync()
		return
	}
	a.loadProjectsLocal()
}

func (a *desktopApp) cancelDataLoad() {
	if a.dataCancel != nil {
		a.dataCancel()
		a.dataCancel = nil
	}
	a.dataLoadSeq++
	if a.dataLoading != nil {
		a.dataLoading.Set(false)
	}
}

// loadDataProjectsAsync fetches the backend's projects.json through the
// connected client. Without a client it clears the list and leaves the
// loading state visible until the connection arrives.
func (a *desktopApp) loadDataProjectsAsync() {
	a.cancelDataLoad()
	client := a.client
	a.dataLoadSeq++
	seq := a.dataLoadSeq
	if client == nil {
		a.projects.Set([]homeProject{})
		a.dataHomeDir.Set("")
		a.dataHasProjectsFile.Set(false)
		a.projectError.Set("")
		return
	}
	ctx, cancel := context.WithCancel(a.rootCtx)
	a.dataCancel = cancel
	a.dataLoading.Set(true)
	a.projectError.Set("")
	go func() {
		defer cancel()
		library, err := client.DataProjects(ctx)
		a.postMain(func() {
			if seq != a.dataLoadSeq {
				return
			}
			a.dataCancel = nil
			a.dataLoading.Set(false)
			if err != nil {
				a.projects.Set([]homeProject{})
				a.projectError.Set("Could not load data projects: " + err.Error())
				return
			}
			a.dataHomeDir.Set(library.HomeDir)
			a.dataHasProjectsFile.Set(library.HasProjectsFile)
			a.projects.Set(homeProjectsFromData(library.Projects))
			a.projectError.Set("")
			if active := a.activeProject.Peek(); active != "" {
				if _, ok := a.projectByID(active); !ok {
					a.activeProject.Set("")
				}
			}
		})
	}()
}

func homeProjectsFromData(projects []desktopclient.DataProject) []homeProject {
	out := make([]homeProject, 0, len(projects))
	for _, project := range projects {
		item := homeProject{
			ID:    project.ID,
			Name:  project.Name,
			Icon:  project.Icon,
			Desc:  project.Desc,
			Color: project.Color,
			BG:    project.BG,
			Path:  project.Path,
			URL:   project.URL,
		}
		if item.Path == "" && item.URL == "" {
			item.Path = item.ID + "/"
		}
		out = append(out, item)
	}
	return out
}

// openProjectURL returns the loopback proxy URL for a backend project page.
func (a *desktopApp) openProjectURL(project homeProject) (string, error) {
	proxy, err := a.ensureDataProxy()
	if err != nil {
		return "", err
	}
	return proxy.Base + "/" + url.PathEscape(project.ID) + "/index.html", nil
}

func (a *desktopApp) ensureDataProxy() (*desktopclient.DataProxy, error) {
	if a.client == nil {
		return nil, errors.New("connect to the backend to open remote projects")
	}
	if a.dataProxy != nil && a.dataProxyClient == a.client {
		return a.dataProxy, nil
	}
	a.closeDataProxy()
	proxy, err := desktopclient.StartDataProxy(a.client)
	if err != nil {
		return nil, err
	}
	a.dataProxy = proxy
	a.dataProxyClient = a.client
	return proxy, nil
}

func (a *desktopApp) closeDataProxy() {
	if a.dataProxy != nil {
		a.dataProxy.Close()
		a.dataProxy = nil
		a.dataProxyClient = nil
	}
}
