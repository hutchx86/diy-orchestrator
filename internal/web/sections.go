package web

import (
	"bytes"
	"html/template"
	"net/http"
	"net/url"

	"github.com/hutchx86/diy-orchestrator/internal/modules"
)

type sectionHostData struct {
	baseData
	Tabs  []sectionTab
	Panel sectionPanel
	Empty bool
}

type sectionTab struct {
	Label string
	Href  string
	On    bool
}

type sectionPanel struct {
	Label string
	Body  template.HTML
	Error string
}

// handleSectionHost renders a module-defined node. The section defaults to the
// first contributor, and ?section=<module>:<key> selects another. A module
// that is disabled loses its sections and, if it was the last contributor, the
// route returns 404.
func (s *Server) handleSectionHost(w http.ResponseWriter, r *http.Request) {
	if s.modules == nil {
		http.NotFound(w, r)
		return
	}
	node, ok := s.modules.ByRoute(r.URL.Path)
	if !ok || node.Kind != modules.SectionHost || !s.modules.Visible(node.Key) {
		http.NotFound(w, r)
		return
	}
	sections := s.modules.Sections(node.Key)
	data := sectionHostData{
		baseData: s.newBase(w, r, node.Label, "", node.Key),
	}
	if len(sections) == 0 {
		data.Empty = true
		s.render(w, "section_host", data)
		return
	}

	labels := make(map[string]int, len(sections))
	for _, section := range sections {
		labels[section.Label]++
	}

	selected := r.URL.Query().Get("section")
	chosen := 0
	for i, section := range sections {
		id := section.ModuleID + ":" + section.Key
		if id == selected {
			chosen = i
		}
		label := section.Label
		if labels[label] > 1 {
			label += " · " + section.ModuleID
		}
		data.Tabs = append(data.Tabs, sectionTab{
			Label: label,
			Href:  "?section=" + url.QueryEscape(id),
		})
	}
	data.Tabs[chosen].On = true

	section := sections[chosen]
	data.Panel.Label = data.Tabs[chosen].Label
	body, err := s.renderSection(r, section)
	if err != nil {
		data.Panel.Error = "Section failed to render: " + err.Error()
	} else {
		data.Panel.Body = body
	}
	s.render(w, "section_host", data)
}

func (s *Server) renderSection(r *http.Request, section modules.Section) (template.HTML, error) {
	var data any
	if section.Data != nil {
		var err error
		data, err = section.Data(r)
		if err != nil {
			return "", err
		}
	}
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, section.Template, data); err != nil {
		return "", err
	}
	// The buffer was produced by html/template, so its values are already
	// escaped in context. Wrapping it is the only way to compose a dynamic
	// section into the shell without a second template pass.
	return template.HTML(buf.String()), nil
}
