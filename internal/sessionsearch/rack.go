package sessionsearch

import (
	"context"
	"time"

	"github.com/icehunter/conduit/internal/session"
)

// Rack implements the same read operations as DB without opening a local DB.
type Rack struct{ Context context.Context }

func params(mode string, f Filter, limit int) map[string]any {
	p := map[string]any{"mode": mode, "project": f.Project, "limit": limit, "exclude": f.ExcludeSessions}
	if !f.After.IsZero() {
		p["after"] = f.After.Format(time.RFC3339Nano)
	}
	if !f.Before.IsZero() {
		p["before"] = f.Before.Format(time.RFC3339Nano)
	}
	return p
}

func (r Rack) windows(p map[string]any) ([]MessageWindow, error) {
	var out []MessageWindow
	err := session.PostSearch(r.Context, p, &out)
	return out, err
}
func (r Rack) Literal(project, query string) ([]MessageWindow, error) {
	return r.windows(map[string]any{"mode": "literal", "project": project, "query": query, "limit": 200})
}
func (r Rack) SearchFiltered(query string, f Filter, limit int) ([]MessageWindow, error) {
	p := params("search", f, limit)
	p["query"] = query
	return r.windows(p)
}
func (r Rack) Scroll(id string, index, _ int) (*MessageWindow, error) {
	rows, err := r.windows(map[string]any{"mode": "scroll", "sid": id, "index": index})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}
func (r Rack) BrowseFiltered(f Filter, limit int) ([]SessionSummary, error) {
	var out []SessionSummary
	err := session.PostSearch(r.Context, params("browse", f, limit), &out)
	return out, err
}
