package skills

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
)

//go:embed content/*/*.md
var contentFS embed.FS

type SkillMeta struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Bytes       int    `json:"bytes"`
}

func List(filter string) ([]SkillMeta, error) {
	f := strings.ToLower(strings.TrimSpace(filter))
	var out []SkillMeta
	err := fs.WalkDir(contentFS, "content", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
			return err
		}
		rel := strings.TrimPrefix(p, "content/")
		name := strings.Split(rel, "/")[0]
		if f != "" && !strings.Contains(strings.ToLower(rel), f) && !strings.Contains(strings.ToLower(name), f) {
			return nil
		}
		b, err := contentFS.ReadFile(p)
		if err != nil {
			return err
		}
		title, desc := extractHeader(string(b))
		out = append(out, SkillMeta{
			Name:        name,
			Path:        rel,
			Title:       title,
			Description: desc,
			Bytes:       len(b),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func Read(target string) (string, string, error) {
	clean := strings.TrimPrefix(strings.TrimSpace(target), "/")
	if clean == "" {
		return "", "", fmt.Errorf("skill path is required; run 'ocean skills list' first")
	}
	candidates := []string{
		path.Join("content", clean),
		path.Join("content", clean, "SKILL.md"),
	}
	if !strings.HasSuffix(clean, ".md") {
		candidates = append(candidates, path.Join("content", clean+".md"))
	}
	for _, c := range candidates {
		b, err := contentFS.ReadFile(c)
		if err == nil {
			return strings.TrimPrefix(c, "content/"), string(b), nil
		}
	}
	return "", "", fmt.Errorf("skill %q not found; run 'ocean skills list' to inspect embedded skills", target)
}

func extractHeader(md string) (string, string) {
	lines := strings.Split(md, "\n")
	title := ""
	desc := ""
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" || t == "---" {
			continue
		}
		if strings.HasPrefix(t, "description:") && desc == "" {
			desc = strings.Trim(strings.TrimSpace(strings.TrimPrefix(t, "description:")), `"`)
			continue
		}
		if strings.HasPrefix(t, "# ") && title == "" {
			title = strings.TrimSpace(strings.TrimPrefix(t, "# "))
			continue
		}
		if title != "" && desc == "" && !strings.HasPrefix(t, "#") {
			desc = t
			break
		}
	}
	return title, desc
}
