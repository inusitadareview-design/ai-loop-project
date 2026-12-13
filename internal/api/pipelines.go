// pipelines.go implements CRUD operations for pipeline YAML files.
// Sprint 15 increment 15e: Pipeline & Cron Job Visual Editor (backend).
//
// Endpoints:
// - POST /api/v1/pipelines — create new pipeline from JSON
// - PUT /api/v1/pipelines/{name} — update existing pipeline
// - DELETE /api/v1/pipelines/{name} — delete pipeline file
// - GET /api/v1/templates — list available prompt templates
//
// Guardrails enforced:
// - G2.2: pipeline name validation (no path traversal)
// - G5.1: wrapped errors with context
// - I2: log all CRUD operations
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog/log"
	"gopkg.in/yaml.v3"

	"github.com/SEU_USUARIO/ai-loop-project/internal/engine"
)

// pipelineNameRegex validates pipeline names: lowercase alphanumeric + underscore/hyphen.
// Prevents path traversal attacks (G2.2).
var pipelineNameRegex = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// createPipeline creates a new pipeline YAML file from JSON request body.
// Validates name format (G2.2), checks for duplicates, and writes to disk.
func (h *handlers) createPipeline(w http.ResponseWriter, r *http.Request) {
	p := &engine.Pipeline{}

	if err := json.NewDecoder(r.Body).Decode(p); err != nil {
		writeError(w, http.StatusBadRequest,
			fmt.Errorf("api: invalid JSON: %w", err))
		return
	}

	// G2.2: validate pipeline name format (prevent path traversal).
	if !pipelineNameRegex.MatchString(p.Name) {
		writeError(w, http.StatusBadRequest,
			fmt.Errorf("api: invalid pipeline name %q (must match %s)",
				p.Name, pipelineNameRegex.String()))
		return
	}

	// Check if pipeline already exists.
	path := filepath.Join(h.cfg.Paths.PipelinesDir, p.Name+".yaml")
	if _, err := os.Stat(path); err == nil {
		writeError(w, http.StatusConflict,
			fmt.Errorf("api: pipeline %q already exists", p.Name))
		return
	}

	// Validate pipeline structure.
	if err := p.Validate(); err != nil {
		writeError(w, http.StatusBadRequest,
			fmt.Errorf("api: pipeline validation failed: %w", err))
		return
	}

	// Serialize to YAML.
	yamlBytes, err := yaml.Marshal(p)
	if err != nil {
		writeError(w, http.StatusInternalServerError,
			fmt.Errorf("api: marshal pipeline to YAML: %w", err))
		return
	}

	// Write to disk.
	if err := os.WriteFile(path, yamlBytes, 0o600); err != nil {
		writeError(w, http.StatusInternalServerError,
			fmt.Errorf("api: write pipeline file: %w", err))
		return
	}
	// The creation mode does not apply to an existing path; force it (G2.5/G2.8).
	if err := os.Chmod(path, 0o600); err != nil {
		writeError(w, http.StatusInternalServerError,
			fmt.Errorf("api: chmod pipeline file: %w", err))
		return
	}

	// I2: log creation.
	log.Info().
		Str("pipeline", p.Name).
		Str("path", path).
		Msg("api: pipeline created")

	// Return the created pipeline detail.
	writeJSON(w, http.StatusCreated, pipelineDetail{
		Pipeline: p,
		Locked:   false,
		Paused:   false,
	})
}

// updatePipeline updates an existing pipeline YAML file.
// Validates name exists, overwrites file with new content.
func (h *handlers) updatePipeline(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if name == "" {
		writeError(w, http.StatusBadRequest,
			errors.New("api: pipeline name is required"))
		return
	}

	// G2.2: validate pipeline name format.
	if !pipelineNameRegex.MatchString(name) {
		writeError(w, http.StatusBadRequest,
			fmt.Errorf("api: invalid pipeline name %q", name))
		return
	}

	path := filepath.Join(h.cfg.Paths.PipelinesDir, name+".yaml")
	// #nosec G703 -- name validated by pipelineNameRegex at :117 before this filepath.Join
	if _, err := os.Stat(path); os.IsNotExist(err) {
		writeError(w, http.StatusNotFound,
			fmt.Errorf("api: pipeline %q not found", name))
		return
	}

	p := &engine.Pipeline{}
	if err := json.NewDecoder(r.Body).Decode(p); err != nil {
		writeError(w, http.StatusBadRequest,
			fmt.Errorf("api: invalid JSON: %w", err))
		return
	}

	// Ensure request name matches URL param.
	p.Name = name

	if err := p.Validate(); err != nil {
		writeError(w, http.StatusBadRequest,
			fmt.Errorf("api: pipeline validation failed: %w", err))
		return
	}

	yamlBytes, err := yaml.Marshal(p)
	if err != nil {
		writeError(w, http.StatusInternalServerError,
			fmt.Errorf("api: marshal pipeline to YAML: %w", err))
		return
	}

	// #nosec G703 -- path derived from p.Name validated by p.Validate() (pipelineNameRegex) at :140 before Marshal/WriteFile
	if err := os.WriteFile(path, yamlBytes, 0o600); err != nil {
		writeError(w, http.StatusInternalServerError,
			fmt.Errorf("api: write pipeline file: %w", err))
		return
	}
	// The creation mode does not apply to an existing path; force it (G2.5/G2.8).
	// #nosec G703 -- same path as :153, already validated by p.Validate() (pipelineNameRegex)
	if err := os.Chmod(path, 0o600); err != nil {
		writeError(w, http.StatusInternalServerError,
			fmt.Errorf("api: chmod pipeline file: %w", err))
		return
	}

	// I2: log update.
	log.Info().
		Str("pipeline", name).
		Str("path", path).
		Msg("api: pipeline updated")

	writeJSON(w, http.StatusOK, pipelineDetail{
		Pipeline: p,
		Locked:   h.isLocked(name),
		Paused:   h.isPaused(name),
	})
}

// deletePipeline deletes a pipeline YAML file.
func (h *handlers) deletePipeline(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if name == "" {
		writeError(w, http.StatusBadRequest,
			errors.New("api: pipeline name is required"))
		return
	}

	// G2.2: validate pipeline name format.
	if !pipelineNameRegex.MatchString(name) {
		writeError(w, http.StatusBadRequest,
			fmt.Errorf("api: invalid pipeline name %q", name))
		return
	}

	path := filepath.Join(h.cfg.Paths.PipelinesDir, name+".yaml")
	// #nosec G703 -- name validated by pipelineNameRegex at :188 before this filepath.Join
	if _, err := os.Stat(path); os.IsNotExist(err) {
		writeError(w, http.StatusNotFound,
			fmt.Errorf("api: pipeline %q not found", name))
		return
	}

	// Check if pipeline is locked (cannot delete locked pipeline).
	if h.isLocked(name) {
		writeError(w, http.StatusConflict,
			fmt.Errorf("api: pipeline %q is locked and cannot be deleted", name))
		return
	}

	// #nosec G703 -- same path as :195, already validated by pipelineNameRegex at :188
	if err := os.Remove(path); err != nil {
		writeError(w, http.StatusInternalServerError,
			fmt.Errorf("api: delete pipeline file: %w", err))
		return
	}

	// I2: log deletion.
	log.Info().
		Str("pipeline", name).
		Str("path", path).
		Msg("api: pipeline deleted")

	writeJSON(w, http.StatusOK, map[string]string{
		"status":   "deleted",
		"pipeline": name,
	})
}

// templateSummary is the response for GET /api/v1/templates.
type templateSummary struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Size int    `json:"size_bytes"`
}

// listTemplates returns all .md files in internal/pipeline/templates/.
func (h *handlers) listTemplates(w http.ResponseWriter, r *http.Request) {
	templateDir := filepath.Join("internal", "pipeline", "templates")

	entries, err := os.ReadDir(templateDir)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSON(w, http.StatusOK, []templateSummary{})
			return
		}
		writeError(w, http.StatusInternalServerError,
			fmt.Errorf("api: read templates dir: %w", err))
		return
	}

	var templates []templateSummary
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}

		path := filepath.Join(templateDir, entry.Name())
		info, err := entry.Info()
		if err != nil {
			log.Warn().Err(err).Str("path", path).
				Msg("api: failed to stat template file")
			continue
		}

		templates = append(templates, templateSummary{
			Name: strings.TrimSuffix(entry.Name(), ".md"),
			Path: path,
			Size: int(info.Size()),
		})
	}

	writeJSON(w, http.StatusOK, templates)
}

// templateContentResponse is the JSON response for GET /api/v1/templates/{name}/content.
type templateContentResponse struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Content string `json:"content"`
}

// getTemplateContent reads and returns the content of a specific template file.
// Used by the TemplateBrowser UI to preview template content before selection.
// G2.2: validates that the requested path is in the whitelist (internal/pipeline/templates/).
func (h *handlers) getTemplateContent(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if name == "" {
		writeError(w, http.StatusBadRequest,
			errors.New("api: template name is required"))
		return
	}

	// G2.2: validate template name (prevent path traversal).
	// Only allow alphanumeric, underscore, and hyphen.
	templateNameRegex := regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`)
	if !templateNameRegex.MatchString(name) {
		writeError(w, http.StatusBadRequest,
			fmt.Errorf("api: invalid template name %q", name))
		return
	}

	templateDir := filepath.Join("internal", "pipeline", "templates")
	path := filepath.Join(templateDir, name+".md")

	// Verify file exists
	// #nosec G703 -- name validated by templateNameRegex at :293 before this filepath.Join; templateDir is a boot-resolved constant
	if _, err := os.Stat(path); os.IsNotExist(err) {
		writeError(w, http.StatusNotFound,
			fmt.Errorf("api: template %q not found", name))
		return
	}

	// Read content
	// #nosec G304,G703 -- same path as :303, already validated by templateNameRegex at :298; templateDir is a boot-resolved constant
	content, err := os.ReadFile(path)
	if err != nil {
		writeError(w, http.StatusInternalServerError,
			fmt.Errorf("api: read template content: %w", err))
		return
	}

	// I2: log the operation
	log.Debug().
		Str("template", name).
		Int("bytes", len(content)).
		Msg("api: template content served")

	writeJSON(w, http.StatusOK, templateContentResponse{
		Name:    name,
		Path:    path,
		Content: string(content),
	})
}
