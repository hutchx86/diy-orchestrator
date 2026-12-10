package web

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/modules"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

func newModuleRegistry(t *testing.T, mods ...modules.Module) *modules.Registry {
	t.Helper()
	reg, err := modules.New(coreNodes(), mods)
	if err != nil {
		t.Fatalf("modules.New: %v", err)
	}
	return reg
}

func newModuleServer(t *testing.T, reg *modules.Registry) *Server {
	t.Helper()
	st, err := store.Open(t.TempDir(), bytes.Repeat([]byte{9}, 32), store.Options{
		KeyTTL:         24 * time.Hour,
		KeyRenewWindow: 8 * time.Hour,
	})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	srv, err := New(Config{
		Store:            st,
		DevNoAuth:        true,
		Modules:          reg,
		StaleAfter:       time.Minute,
		ReportsPerMinute: 60,
		Now:              func() time.Time { return time.Unix(0, 0) },
	})
	if err != nil {
		t.Fatalf("web.New: %v", err)
	}
	return srv
}

func panelFS(name, body string) fstest.MapFS {
	return fstest.MapFS{
		name + ".html": &fstest.MapFile{Data: []byte(body)},
	}
}

func sectionModule(id, label, panel, body string) modules.Module {
	return modules.Module{
		ID:        id,
		Version:   "1",
		Templates: panelFS(panel, `{{define "`+panel+`"}}`+body+`{{end}}`),
		Nodes: []modules.Node{{
			Key: "targets", Label: label, Route: "/targets", Order: 20, Kind: modules.SectionHost,
		}},
		Sections: []modules.Section{{
			NodeKey: "targets", Key: "list", Label: label + " list", Template: panel,
		}},
	}
}

func get(t *testing.T, srv *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestModuleNodeAppearsInNavAndRenders(t *testing.T) {
	reg, err := modules.New(coreNodes(), []modules.Module{{
		ID:        "targets",
		Version:   "1",
		Templates: panelFS("targets_panel", `{{define "targets_panel"}}<div class="target-body">{{.Name}}</div>{{end}}`),
		Nodes:     []modules.Node{{Key: "targets", Label: "Targets", Route: "/targets", Order: 20, Kind: modules.SectionHost}},
		Sections: []modules.Section{{
			NodeKey: "targets", Key: "list", Label: "Target list", Template: "targets_panel",
			Data: func(*http.Request) (any, error) { return map[string]string{"Name": "alpha"}, nil },
		}},
	}})
	if err != nil {
		t.Fatalf("modules.New: %v", err)
	}
	srv := newModuleServer(t, reg)

	nav := get(t, srv, "/")
	if nav.Code != http.StatusOK {
		t.Fatalf("GET / = %d", nav.Code)
	}
	if !strings.Contains(nav.Body.String(), `href="/targets"`) {
		t.Fatalf("nav does not contain the module node:\n%s", nav.Body.String())
	}

	page := get(t, srv, "/targets")
	if page.Code != http.StatusOK {
		t.Fatalf("GET /targets = %d", page.Code)
	}
	body := page.Body.String()
	if !strings.Contains(body, `<div class="target-body">alpha</div>`) {
		t.Fatalf("section body missing:\n%s", body)
	}
	if !strings.Contains(body, "Target list") {
		t.Fatalf("section label missing:\n%s", body)
	}
}

func TestDisabledModuleRemovesNavAndRoute(t *testing.T) {
	reg := newModuleRegistry(t, sectionModule("targets", "Targets", "targets_panel", `targets`))
	srv := newModuleServer(t, reg)

	if rec := get(t, srv, "/"); !strings.Contains(rec.Body.String(), `href="/targets"`) {
		t.Fatal("enabled module should appear in the nav")
	}
	if err := reg.SetEnabled("targets", false); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	if rec := get(t, srv, "/"); strings.Contains(rec.Body.String(), `href="/targets"`) {
		t.Fatal("disabled module should not appear in the nav")
	}
	if rec := get(t, srv, "/targets"); rec.Code != http.StatusNotFound {
		t.Fatalf("disabled module route = %d, want 404", rec.Code)
	}
}

func TestSectionOutputIsEscaped(t *testing.T) {
	reg, err := modules.New(coreNodes(), []modules.Module{{
		ID:        "targets",
		Version:   "1",
		Templates: panelFS("targets_panel", `{{define "targets_panel"}}<p>{{.Name}}</p>{{end}}`),
		Nodes:     []modules.Node{{Key: "targets", Label: "Targets", Route: "/targets", Order: 20, Kind: modules.SectionHost}},
		Sections: []modules.Section{{
			NodeKey: "targets", Key: "list", Label: "Targets", Template: "targets_panel",
			Data: func(*http.Request) (any, error) {
				return map[string]string{"Name": `<script>alert(1)</script>`}, nil
			},
		}},
	}})
	if err != nil {
		t.Fatalf("modules.New: %v", err)
	}
	srv := newModuleServer(t, reg)
	body := get(t, srv, "/targets").Body.String()
	if !strings.Contains(body, `&lt;script&gt;alert(1)&lt;/script&gt;`) {
		t.Fatalf("section value was not escaped:\n%s", body)
	}
	if strings.Contains(body, `>alert(1)<`) {
		t.Fatalf("raw section value reached the page:\n%s", body)
	}
}

func TestSharedNodeTabsSelectSections(t *testing.T) {
	reg, err := modules.New(coreNodes(), []modules.Module{
		sectionModule("mod-a", "Targets", "a_panel", `<div class="a-body">A body</div>`),
		sectionModule("mod-b", "Targets", "b_panel", `<div class="b-body">B body</div>`),
	})
	if err != nil {
		t.Fatalf("modules.New: %v", err)
	}
	srv := newModuleServer(t, reg)

	first := get(t, srv, "/targets").Body.String()
	if !strings.Contains(first, "A body") {
		t.Fatalf("first tab should be mod-a:\n%s", first)
	}
	if strings.Contains(first, "B body") {
		t.Fatalf("second tab leaked into the first panel:\n%s", first)
	}
	if !strings.Contains(first, "Targets list · mod-a") || !strings.Contains(first, "Targets list · mod-b") {
		t.Fatalf("both tab labels should render with their module id:\n%s", first)
	}

	second := get(t, srv, "/targets?section=mod-b%3Alist").Body.String()
	if !strings.Contains(second, "B body") {
		t.Fatalf("selected tab should render mod-b:\n%s", second)
	}
	if strings.Contains(second, "A body") {
		t.Fatalf("unselected tab leaked into the panel:\n%s", second)
	}
}

func TestSectionErrorIsIsolated(t *testing.T) {
	reg, err := modules.New(coreNodes(), []modules.Module{{
		ID:        "targets",
		Version:   "1",
		Templates: panelFS("targets_panel", `{{define "targets_panel"}}targets{{end}}`),
		Nodes:     []modules.Node{{Key: "targets", Label: "Targets", Route: "/targets", Order: 20, Kind: modules.SectionHost}},
		Sections: []modules.Section{{
			NodeKey: "targets", Key: "list", Label: "Targets", Template: "targets_panel",
			Data: func(*http.Request) (any, error) { return nil, http.ErrNotSupported },
		}},
	}})
	if err != nil {
		t.Fatalf("modules.New: %v", err)
	}
	srv := newModuleServer(t, reg)
	rec := get(t, srv, "/targets")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /targets = %d, want the shell to survive", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Section failed to render") {
		t.Fatalf("section error is not shown:\n%s", rec.Body.String())
	}
}

func TestReservedModuleRouteRejected(t *testing.T) {
	reg := newModuleRegistry(t, modules.Module{
		ID:      "bad",
		Version: "1",
		Nodes:   []modules.Node{{Key: "bad", Label: "Bad", Route: "/hosts/special", Kind: modules.SectionHost}},
	})
	_, err := New(Config{
		Store:     mustStore(t),
		DevNoAuth: true,
		Modules:   reg,
	})
	if err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("err = %v, want a reserved route error", err)
	}
}

func TestModuleTemplateCollisionRejected(t *testing.T) {
	reg := newModuleRegistry(t, modules.Module{
		ID:        "bad",
		Version:   "1",
		Templates: panelFS("bad_panel", `{{define "head"}}clobbered{{end}}`),
		Nodes:     []modules.Node{{Key: "targets", Label: "Targets", Route: "/targets", Kind: modules.SectionHost}},
		Sections:  []modules.Section{{NodeKey: "targets", Key: "list", Label: "Targets", Template: "head"}},
	})
	_, err := New(Config{
		Store:     mustStore(t),
		DevNoAuth: true,
		Modules:   reg,
	})
	if err == nil || !strings.Contains(err.Error(), "already defined") {
		t.Fatalf("err = %v, want a template collision error", err)
	}
}

func mustStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir(), bytes.Repeat([]byte{9}, 32), store.Options{
		KeyTTL:         24 * time.Hour,
		KeyRenewWindow: 8 * time.Hour,
	})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	return st
}
