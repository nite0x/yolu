package issue

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type ProviderError struct {
	Status     int
	RetryAfter time.Duration
}

func (e *ProviderError) Error() string {
	switch e.Status {
	case 401, 403:
		return "source authorization denied"
	case 404, 410:
		return "source resource unavailable"
	case 429:
		return "source API rate limit exceeded"
	}
	return fmt.Sprintf("source API request failed (HTTP %d)", e.Status)
}
func requestJSON(ctx context.Context, client *http.Client, method, url, token string, body, out any, github bool) (http.Header, error) {
	var payload []byte
	var err error
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return nil, err
		}
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	// Never forward Authorization across a redirect, including a plugin-controlled URL.
	guarded := *client
	if guarded.Timeout <= 0 {
		guarded.Timeout = 30 * time.Second
	}
	guarded.CheckRedirect = func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }
	for attempt := 0; attempt < 3; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("invalid source request")
		}
		if github {
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Accept", "application/vnd.github+json")
			req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		} else {
			req.Header.Set("Authorization", token)
		}
		req.Header.Set("User-Agent", "Yolu/issue-source")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := guarded.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if attempt == 2 || method != "GET" {
				return nil, fmt.Errorf("source network request failed")
			}
			if err = waitRetry(ctx, time.Duration(attempt+1)*200*time.Millisecond); err != nil {
				return nil, err
			}
			continue
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if out == nil {
				resp.Body.Close()
				return resp.Header, nil
			}
			err = json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
			resp.Body.Close()
			if err != nil {
				return nil, fmt.Errorf("invalid source API response")
			}
			return resp.Header, nil
		}
		resp.Body.Close()
		retry := time.Duration(0)
		if seconds, e := strconv.Atoi(resp.Header.Get("Retry-After")); e == nil && seconds > 0 {
			retry = time.Duration(seconds) * time.Second
		}
		if until, e := http.ParseTime(resp.Header.Get("Retry-After")); e == nil {
			retry = time.Until(until)
		}
		limited := resp.StatusCode == 429 || (resp.StatusCode == 403 && resp.Header.Get("X-RateLimit-Remaining") == "0")
		if limited && retry <= 0 {
			if reset, e := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); e == nil {
				retry = time.Until(time.Unix(reset, 0))
			}
		}
		if retry <= 0 {
			retry = time.Duration(attempt+1) * time.Second
		}
		if attempt < 2 && method == "GET" && (limited || resp.StatusCode >= 500) && retry <= 30*time.Second {
			if err = waitRetry(ctx, retry); err != nil {
				return nil, err
			}
			continue
		}
		status := resp.StatusCode
		if limited {
			status = 429
		}
		return resp.Header, &ProviderError{Status: status, RetryAfter: retry}
	}
	return nil, fmt.Errorf("source request exhausted retries")
}
func waitRetry(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
func nextPage(header http.Header) string {
	for _, part := range strings.Split(header.Get("Link"), ",") {
		if strings.Contains(part, `rel="next"`) {
			start, end := strings.Index(part, "<"), strings.Index(part, ">")
			if start >= 0 && end > start {
				return part[start+1 : end]
			}
		}
	}
	return ""
}
