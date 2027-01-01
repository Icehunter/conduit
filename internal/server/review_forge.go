package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type reviewResult struct {
	Items     []reviewItem `json:"items"`
	Diff      string       `json:"diff"`
	Truncated bool         `json:"truncated"`
}

type reviewItem struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Author string `json:"author"`
	Base   string `json:"base"`
	Head   string `json:"head"`
}

var reviewSegment = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

// Use the exact operator-selected HTTPS authority. Never derive a destination
// from a redirect, a PR's fork, or pagination links returned by the forge.
func reviewEndpoint(provider, repo, server string) (string, error) {
	u, err := url.Parse(repo)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(repo, "?#%") || len(repo) > 2048 {
		return "", errors.New("enter an HTTPS repository URL without credentials, query or fragment")
	}
	if strings.HasSuffix(u.Host, ":") {
		return "", errors.New("invalid repository port")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return "", errors.New("invalid repository port")
		}
	}
	u.Host = strings.ToLower(strings.TrimSuffix(u.Host, ":443"))
	saved := server != ""
	if saved {
		base, err := url.Parse(server)
		if err != nil || base.Scheme != "https" || u.Host != base.Host || !strings.HasPrefix(u.Path, base.Path+"/") {
			return "", errors.New("enter a repository URL on the selected account’s server")
		}
		u.Path = strings.TrimPrefix(u.Path, base.Path)
	} else {
		server = "https://" + u.Host
	}
	path := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), "/"), ".git")
	parts := strings.Split(path, "/")
	if len(parts) < 2 {
		return "", errors.New("include the owner and repository name")
	}
	for _, part := range parts {
		if !reviewSegment.MatchString(part) || part == "." || part == ".." {
			return "", errors.New("invalid repository path")
		}
	}
	switch provider {
	case "github":
		if len(parts) != 2 {
			return "", errors.New("expected a GitHub owner and repository")
		}
		return connectionAPI(provider, server) + "/repos/" + path + "/pulls", nil
	case "gitlab":
		return connectionAPI(provider, server) + "/projects/" + url.PathEscape(path) + "/merge_requests", nil
	case "gitea":
		if len(parts) > 2 {
			// For a saved account never infer a different API prefix from the repository URL.
			if saved {
				return "", errors.New("expected a Gitea owner and repository under the selected server")
			}
			server += "/" + strings.Join(parts[:len(parts)-2], "/")
		}
		return connectionAPI(provider, server) + "/repos/" + strings.Join(parts[len(parts)-2:], "/") + "/pulls", nil
	default:
		return "", errors.New("choose GitHub, GitLab or Gitea")
	}
}

const reviewDiffLimit = 256 << 10

func fetchReview(ctx context.Context, provider, endpoint, token, method string, number int) (reviewResult, error) {
	var result reviewResult
	if number < 0 {
		return result, errors.New("invalid review number")
	}
	accept := "application/json"
	if number == 0 {
		switch provider {
		case "github":
			endpoint += "?state=open&per_page=100"
		case "gitlab":
			endpoint += "?state=opened&per_page=100"
		case "gitea":
			endpoint += "?state=open&limit=100"
		}
	} else {
		endpoint += "/" + strconv.Itoa(number)
		switch provider {
		case "github":
			accept = "application/vnd.github.diff"
		case "gitlab":
			endpoint += "/raw_diffs"
		case "gitea":
			endpoint += ".diff"
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return result, errors.New("invalid review endpoint")
	}
	req.Header.Set("Accept", accept)
	if token != "" {
		switch {
		case method == "oauth" || provider == "github":
			req.Header.Set("Authorization", "Bearer "+token)
		case provider == "gitlab":
			req.Header.Set("PRIVATE-TOKEN", token)
		case provider == "gitea":
			req.Header.Set("Authorization", "token "+token)
		}
	}
	client := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		return result, errors.New("could not reach the review service over HTTPS")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return result, errors.New("access denied. Check the token and repository read permissions")
	case http.StatusNotFound:
		return result, errors.New("repository or review not found. Check the URL and repository access")
	default:
		return result, fmt.Errorf("review service returned HTTP %d", resp.StatusCode)
	}
	limit := 8 << 20
	if number != 0 {
		limit = reviewDiffLimit
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return result, errors.New("could not read the review response")
	}
	if number != 0 {
		if len(body) > limit {
			result.Truncated = true
			body = body[:limit]
		}
		if len(body) > 0 && !strings.HasPrefix(string(body), "diff --git ") {
			return result, errors.New("expected a unified Git diff from the review service")
		}
		result.Diff = strings.ToValidUTF8(string(body), "�")
		return result, nil
	}
	if len(body) > limit {
		return result, errors.New("review list exceeds the response limit")
	}
	result.Truncated = resp.Header.Get("X-Next-Page") != "" || strings.Contains(resp.Header.Get("Link"), `rel="next"`)
	result.Items, err = reviewItems(provider, body)
	return result, err
}

func reviewItems(provider string, body []byte) ([]reviewItem, error) {
	// GitLab's project-local IID is the number accepted by the raw diff route.
	var rows []struct {
		Number     int
		Title      string
		User       struct{ Login string }
		Base, Head struct{ Ref string }
		IID        int
		Author     struct{ Username string }
		Source     string `json:"source_branch"`
		Target     string `json:"target_branch"`
	}
	if err := json.Unmarshal(body, &rows); err != nil || rows == nil {
		return nil, errors.New("expected a list of open reviews")
	}
	items := make([]reviewItem, 0, len(rows))
	for _, row := range rows {
		item := reviewItem{Number: row.Number, Title: row.Title, Author: row.User.Login, Base: row.Base.Ref, Head: row.Head.Ref}
		if provider == "gitlab" {
			item.Number, item.Author, item.Base, item.Head = row.IID, row.Author.Username, row.Target, row.Source
		}
		if item.Number <= 0 {
			return nil, errors.New("missing review number")
		}
		items = append(items, item)
	}
	return items, nil
}
