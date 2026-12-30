package schema

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"sort"
	"strings"
	"sync"
)

//go:embed catalog.json.gz
var catalogGZ []byte

type ParamSchema struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	In          string   `json:"in"` // query, form, file, body
	Required    bool     `json:"required,omitempty"`
	Flag        string   `json:"flag,omitempty"`
	Description string   `json:"description,omitempty"`
	ModelRef    string   `json:"model_ref,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	EnumDesc    string   `json:"enum_desc,omitempty"`
}

type FieldSchema struct {
	JSONName    string   `json:"json_name"`
	Type        string   `json:"type"`
	Required    bool     `json:"required,omitempty"`
	Description string   `json:"description,omitempty"`
	ModelRef    string   `json:"model_ref,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	EnumDesc    string   `json:"enum_desc,omitempty"`
}

type ModelSchema struct {
	Name        string        `json:"name"`
	Kind        string        `json:"kind"` // struct | enum
	Description string        `json:"description,omitempty"`
	Fields      []FieldSchema `json:"fields,omitempty"`
	Enum        []string      `json:"enum,omitempty"`
}

type EndpointSchema struct {
	ID          string        `json:"id"`
	Domain      string        `json:"domain"`
	Version     string        `json:"version"`
	Method      string        `json:"method"`
	Path        string        `json:"path"`
	ContentType string        `json:"content_type"`
	Description string        `json:"description,omitempty"`
	Risk        string        `json:"risk"`
	BatchCap    int           `json:"batch_cap,omitempty"`
	Params      []ParamSchema `json:"params,omitempty"`
	BodyModel   string        `json:"body_model,omitempty"`
	DocURL      string        `json:"doc_url"`
}

type Catalog struct {
	SourceSDK     string                 `json:"source_sdk"`
	TotalSDKFiles int                    `json:"total_sdk_files"`
	EndpointCount int                    `json:"endpoint_count"`
	ModelCount    int                    `json:"model_count"`
	Endpoints     []EndpointSchema       `json:"endpoints"`
	Models        map[string]ModelSchema `json:"models"`

	byID   map[string]*EndpointSchema
	byPath map[string]*EndpointSchema
}

var (
	loadOnce sync.Once
	cached   *Catalog
	loadErr  error
)

func Load() (*Catalog, error) {
	loadOnce.Do(func() {
		gr, err := gzip.NewReader(bytes.NewReader(catalogGZ))
		if err != nil {
			loadErr = err
			return
		}
		defer gr.Close()

		var cat Catalog
		if err := json.NewDecoder(gr).Decode(&cat); err != nil {
			loadErr = err
			return
		}
		cat.byID = make(map[string]*EndpointSchema, len(cat.Endpoints))
		cat.byPath = make(map[string]*EndpointSchema, len(cat.Endpoints))
		for i := range cat.Endpoints {
			ep := &cat.Endpoints[i]
			cat.byID[strings.ToLower(ep.ID)] = ep
			cat.byPath[normalizePath(ep.Path)] = ep
		}
		cached = &cat
	})
	return cached, loadErr
}

func normalizePath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "https://api.oceanengine.com")
	p = strings.TrimPrefix(p, "http://api.oceanengine.com")
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if !strings.HasPrefix(p, "/open_api/") && !strings.HasPrefix(p, "/open_api") {
		p = "/open_api" + p
	}
	if !strings.HasSuffix(p, "/") {
		p = p + "/"
	}
	return strings.ToLower(p)
}

func (c *Catalog) DomainCounts() map[string]int {
	counts := map[string]int{}
	for _, ep := range c.Endpoints {
		counts[ep.Domain]++
	}
	return counts
}

func (c *Catalog) Filter(domain, search string) []EndpointSchema {
	dom := strings.ToLower(strings.TrimSpace(domain))
	q := strings.ToLower(strings.TrimSpace(search))
	var out []EndpointSchema
	for _, ep := range c.Endpoints {
		if dom != "" && strings.ToLower(ep.Domain) != dom {
			continue
		}
		if q != "" {
			hay := strings.ToLower(ep.ID + " " + ep.Path + " " + ep.Description + " " + ep.Domain)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, ep)
	}
	return out
}

func (c *Catalog) LookupByPath(path string) *EndpointSchema {
	if ep, ok := c.byPath[normalizePath(path)]; ok {
		return ep
	}
	return nil
}

// Find resolves an endpoint by exact ID, path, or short alias (e.g. "project.create" -> "project.create.v3.0").
// If no single exact match exists, returns nil and up to 10 close candidates.
func (c *Catalog) Find(query string) (*EndpointSchema, []EndpointSchema) {
	raw := strings.TrimSpace(query)
	if raw == "" {
		return nil, nil
	}
	lower := strings.ToLower(raw)

	// 1. Exact ID match
	if ep, ok := c.byID[lower]; ok {
		return ep, nil
	}
	// 2. Exact path match
	if strings.Contains(raw, "/") {
		if ep, ok := c.byPath[normalizePath(raw)]; ok {
			return ep, nil
		}
	}
	// 3. Space or colon separated -> dot notation
	dotNorm := strings.ReplaceAll(strings.ReplaceAll(lower, " ", "."), ":", ".")
	if ep, ok := c.byID[dotNorm]; ok {
		return ep, nil
	}
	// 4. Prefer v3.0 / v2 suffix when caller omits version (e.g. "project.create")
	for _, suffix := range []string{".v3.0", ".2", ".oauth2"} {
		if ep, ok := c.byID[dotNorm+suffix]; ok {
			return ep, nil
		}
	}

	// 5. Substring candidates
	var candidates []EndpointSchema
	for _, ep := range c.Endpoints {
		if strings.Contains(strings.ToLower(ep.ID), dotNorm) || strings.Contains(strings.ToLower(ep.Path), lower) {
			candidates = append(candidates, ep)
		}
	}
	if len(candidates) == 1 {
		return &candidates[0], nil
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].ID < candidates[j].ID
	})
	if len(candidates) > 12 {
		candidates = candidates[:12]
	}
	return nil, candidates
}

// ExpandEndpoint builds the full Agent-friendly JSON schema including referenced nested models.
func (c *Catalog) ExpandEndpoint(ep *EndpointSchema, maxDepth int) map[string]any {
	if maxDepth <= 0 {
		maxDepth = 4
	}
	models := map[string]ModelSchema{}
	visited := map[string]bool{}

	var walk func(name string, depth int)
	walk = func(name string, depth int) {
		if name == "" || depth > maxDepth || visited[name] {
			return
		}
		m, ok := c.Models[name]
		if !ok {
			return
		}
		visited[name] = true
		models[name] = m
		for _, f := range m.Fields {
			if f.ModelRef != "" {
				walk(f.ModelRef, depth+1)
			}
		}
	}

	if ep.BodyModel != "" {
		walk(ep.BodyModel, 1)
	}
	for _, p := range ep.Params {
		if p.ModelRef != "" {
			walk(p.ModelRef, 1)
		}
	}

	out := map[string]any{
		"id":           ep.ID,
		"domain":       ep.Domain,
		"version":      ep.Version,
		"method":       ep.Method,
		"path":         ep.Path,
		"content_type": ep.ContentType,
		"description":  ep.Description,
		"params":       ep.Params,
		"_meta": map[string]any{
			"risk":      ep.Risk,
			"batch_cap": ep.BatchCap,
			"doc_url":   ep.DocURL,
		},
	}
	if ep.BodyModel != "" {
		out["body_model"] = ep.BodyModel
		if rootM, ok := c.Models[ep.BodyModel]; ok {
			out["body"] = rootM
		}
	}
	if len(models) > 0 {
		out["models"] = models
	}
	return out
}
