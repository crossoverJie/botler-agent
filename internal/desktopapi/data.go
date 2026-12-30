package desktopapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// DataProject is one entry of the botler-home projects.json served to the
// desktop Data page.
type DataProject struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Icon  string `json:"icon,omitempty"`
	Desc  string `json:"desc,omitempty"`
	Color string `json:"color,omitempty"`
	BG    string `json:"bg,omitempty"`
	Path  string `json:"path,omitempty"`
	URL   string `json:"url,omitempty"`
}

type dataProjectsResponse struct {
	HomeDir         string        `json:"home_dir"`
	Projects        []DataProject `json:"projects"`
	HasProjectsFile bool          `json:"has_projects_file"`
}

func (s *Server) dataRoutes() {
	s.mux.HandleFunc("GET /v1/data/projects", s.handleDataProjects)
	s.mux.HandleFunc("GET /v1/data/projects/{id}", s.handleDataProjectFile)
	s.mux.HandleFunc("GET /v1/data/projects/{id}/{path...}", s.handleDataProjectFile)
}

// handleDataProjects returns the projects.json of the backend's
// BOTLER_HOME_DIR. A missing projects.json is an empty library, not an error.
func (s *Server) handleDataProjects(w http.ResponseWriter, _ *http.Request) {
	home := strings.TrimSpace(s.configFn().BotlerHomeDir)
	if home == "" {
		writeError(w, http.StatusBadRequest, "BOTLER_HOME_DIR is not configured on the backend")
		return
	}
	projects, err := readDataProjects(home)
	hasFile := true
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusInternalServerError, "read projects.json failed: "+err.Error())
			return
		}
		hasFile = false
	}
	if projects == nil {
		projects = []DataProject{}
	}
	writeJSON(w, http.StatusOK, dataProjectsResponse{
		HomeDir:         filepath.Clean(home),
		Projects:        projects,
		HasProjectsFile: hasFile,
	})
}

// handleDataProjectFile serves one static file of a project under the
// backend's BOTLER_HOME_DIR. Only projects listed in projects.json are
// reachable, and every resolved path must stay inside that project's root.
func (s *Server) handleDataProjectFile(w http.ResponseWriter, r *http.Request) {
	home := strings.TrimSpace(s.configFn().BotlerHomeDir)
	if home == "" {
		writeError(w, http.StatusBadRequest, "BOTLER_HOME_DIR is not configured on the backend")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusNotFound, "project not found")
		return
	}
	projects, err := readDataProjects(home)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "projects.json not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "read projects.json failed")
		return
	}
	project, ok := findDataProject(projects, id)
	if !ok {
		writeError(w, http.StatusNotFound, "project not found")
		return
	}
	if strings.TrimSpace(project.URL) != "" {
		writeError(w, http.StatusNotFound, "project opens an external URL")
		return
	}
	homeReal, err := filepath.EvalSymlinks(filepath.Clean(home))
	if err != nil {
		writeError(w, http.StatusNotFound, "BOTLER_HOME_DIR not found")
		return
	}
	root, err := resolveDataProjectRoot(homeReal, project.Path)
	if err != nil {
		writeError(w, http.StatusNotFound, "project directory not found")
		return
	}
	rel := r.PathValue("path")
	target := filepath.Join(root, filepath.FromSlash(rel))
	if !pathWithin(root, target) {
		writeError(w, http.StatusForbidden, "path escapes project")
		return
	}
	if info, statErr := os.Stat(target); statErr == nil && info.IsDir() {
		target = filepath.Join(target, "index.html")
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		writeError(w, http.StatusNotFound, "file not found")
		return
	}
	if !pathWithin(root, resolved) {
		writeError(w, http.StatusForbidden, "path escapes project")
		return
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		writeError(w, http.StatusNotFound, "file not found")
		return
	}
	file, err := os.Open(resolved)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "read file failed")
		return
	}
	defer file.Close()
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

func readDataProjects(home string) ([]DataProject, error) {
	raw, err := os.ReadFile(filepath.Join(home, "projects.json"))
	if err != nil {
		return nil, err
	}
	var doc struct {
		Projects []DataProject `json:"projects"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	return doc.Projects, nil
}

func findDataProject(projects []DataProject, id string) (DataProject, bool) {
	for _, project := range projects {
		if project.ID == id {
			return project, true
		}
	}
	return DataProject{}, false
}

func resolveDataProjectRoot(homeReal, projectPath string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(strings.TrimSpace(projectPath)))
	if clean == "." || clean == string(filepath.Separator) {
		return homeReal, nil
	}
	if filepath.IsAbs(clean) {
		return "", errors.New("project path must be relative")
	}
	candidate := filepath.Join(homeReal, clean)
	if !pathWithin(homeReal, candidate) {
		return "", errors.New("project path escapes home")
	}
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", err
	}
	if !pathWithin(homeReal, resolved) {
		return "", errors.New("project path escapes home")
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", errors.New("project directory not found")
	}
	return resolved, nil
}

func pathWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
