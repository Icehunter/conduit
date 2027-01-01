package session

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/icehunter/conduit/internal/settings"
)

var rackToken string

const legacyEndpoint = "http://127.0.0.1:17480/v1/conduit"

var endpoint = legacyEndpoint

func rackEndpoint(origin string) (string, error) {
	if origin == "" {
		return legacyEndpoint, nil
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("sessionStorageURL must be an HTTPS origin")
	}
	return "https://" + u.Host + "/v1/conduit", nil
}

var client = &http.Client{Timeout: 3 * time.Minute, Transport: &http.Transport{ResponseHeaderTimeout: 12 * time.Second}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// ConfigureRack is called once before starting any command. A configured but
// unavailable store must never fall back to the old local archive.
func ConfigureRack() error {
	cfg, err := settings.LoadConduitConfig()
	if err != nil {
		return fmt.Errorf("read session storage configuration: %w", err)
	}
	switch cfg.SessionStorage {
	case "", "local":
		rackToken = ""
		return nil
	case "postgresql":
	default:
		return fmt.Errorf("sessionStorage must be local or postgresql")
	}
	target, err := rackEndpoint(cfg.SessionStorageURL)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path := filepath.Join(home, ".config", "conduit-rack", "token")
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("rack configuration: %w", err)
	}
	endpoint = target
	rackToken = strings.TrimSpace(string(b))
	if rackToken == "" {
		return fmt.Errorf("empty rack token")
	}
	return nil
}
func Remote() bool { return rackToken != "" }

func query(path string) url.Values {
	return url.Values{"project": {filepath.Base(filepath.Dir(path))}, "sid": {strings.TrimSuffix(filepath.Base(path), ".jsonl")}}
}
func request(q url.Values, b []byte) (*http.Response, error) {
	method := "GET"
	if b != nil {
		method = "POST"
	}
	req, err := http.NewRequestWithContext(context.Background(), method, endpoint+"?"+q.Encode(), bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", rackToken)
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("rack session service: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		_ = res.Body.Close()
		return nil, fmt.Errorf("rack session service returned %d", res.StatusCode)
	}
	return res, nil
}
func remoteList(dir string) ([]SessionMeta, error) {
	res, err := request(url.Values{"project": {filepath.Base(dir)}}, nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var out []SessionMeta
	if err = json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].FilePath = filepath.Join(dir, out[i].ID+".jsonl")
	}
	return out, nil
}
func bankName() string {
	cwd, _ := os.Getwd()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "git", "rev-parse", "--path-format=absolute", "--git-common-dir").Output(); err == nil {
		cwd = filepath.Dir(strings.TrimSpace(string(out)))
	}
	return "coding-agent::" + filepath.Base(cwd)
}

func (s *Session) writeRack(op string, data []byte, expected int) error {
	q := query(s.FilePath)
	q.Set("op", op)
	q.Set("expected", strconv.Itoa(expected))
	q.Set("digest", fmt.Sprintf("%x", sha256.Sum256(data)))
	if s.bank == "" {
		s.bank = bankName()
	}
	q.Set("bank", s.bank)
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	q.Set("request", fmt.Sprintf("%x", id))
	for attempt := 0; attempt < 2; attempt++ {
		res, err := request(q, data)
		if err == nil {
			var n int64
			err = json.NewDecoder(res.Body).Decode(&n)
			_ = res.Body.Close()
			if err == nil {
				return nil
			}
		}
		if attempt == 1 {
			return err
		}
	}
	return fmt.Errorf("unconfirmed rack write")
}

func openMeta(path string) (io.ReadCloser, error) {
	if !Remote() {
		return os.Open(path)
	}
	q := query(path)
	q.Set("view", "meta")
	res, err := request(q, nil)
	if err != nil {
		return nil, err
	}
	return res.Body, nil
}
func readMeta(path string) ([]byte, error) {
	if !Remote() {
		return os.ReadFile(path)
	}
	f, err := openMeta(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}
func streamRack(path, view string, consume func(io.Reader) error) error {
	q := query(path)
	q.Set("view", view)
	res, err := request(q, nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	n, err := strconv.ParseInt(res.Header.Get("X-Size"), 10, 64)
	if err != nil {
		return err
	}
	gz, err := gzip.NewReader(res.Body)
	if err != nil {
		return err
	}
	defer func() { _ = gz.Close() }()
	r := &io.LimitedReader{R: gz, N: n + 1}
	if err = consume(r); err != nil {
		return err
	}
	if r.N != 1 {
		return fmt.Errorf("rack transcript length mismatch")
	}
	return nil
}

// StreamTranscript supplies the original session records, including message IDs,
// without loading an entire rack transcript into memory.
func StreamTranscript(path string, consume func(io.Reader) error) error {
	if Remote() {
		return streamRack(path, "raw", consume)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return consume(f)
}

func readRaw(path string) ([]byte, error) {
	if !Remote() {
		return os.ReadFile(path)
	}
	var b bytes.Buffer
	err := streamRack(path, "raw", func(r io.Reader) error { _, e := b.ReadFrom(r); return e })
	return b.Bytes(), err
}
func rackLines(path string) int {
	q := query(path)
	q.Set("view", "stat")
	res, err := request(q, nil)
	if err != nil {
		return 0
	}
	defer res.Body.Close()
	var stat struct{ Lines int }
	if json.NewDecoder(res.Body).Decode(&stat) != nil {
		return 0
	}
	return stat.Lines
}

// PostSearch sends the search in the request body so queries stay out of URLs.
func PostSearch(ctx context.Context, payload, out any) error {
	if !Remote() {
		return fmt.Errorf("PostgreSQL session storage is disabled")
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/search", bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", rackToken)
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("rack search: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("rack search returned %d", res.StatusCode)
	}
	return json.NewDecoder(res.Body).Decode(out)
}
