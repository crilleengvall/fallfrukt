package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// Kontaktadress i User-Agent. Sätts när projektets adress finns.
// TODO: ersätt med riktig adress (t.ex. mailto:kontakt@fallfrukt.com).
const kontakt = "+https://fallfrukt.com/om/"

const userAgent = "Fallfrukt-hamtning/1.0 (" + kontakt + ")"

var errNotFound = errors.New("hittades inte (404)")

// Client är en försiktig HTTP-klient mot riksdagens öppna data:
// fast bas-URL (följer aldrig URL:er från svaren), timeout per anrop,
// begränsad svarsstorlek och minsta avstånd mellan anrop.
type Client struct {
	base        *url.URL
	http        *http.Client
	minInterval time.Duration
	retries     int

	mu   sync.Mutex
	last time.Time
}

func NewClient(base string, minInterval, timeout time.Duration) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	return &Client{
		base:        u,
		http:        &http.Client{Timeout: timeout},
		minInterval: minInterval,
		retries:     3,
	}, nil
}

func (c *Client) wait(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d := time.Until(c.last.Add(c.minInterval)); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	c.last = time.Now()
	return nil
}

// Get hämtar path (relativ bas-URL) med query q. Svar större än maxBytes
// ger fel i stället för att trunkeras tyst.
func (c *Client) Get(ctx context.Context, path string, q url.Values, maxBytes int64) ([]byte, error) {
	u := *c.base
	u.Path = c.base.Path + path
	u.RawQuery = q.Encode()

	var lastErr error
	for attempt := 0; attempt <= c.retries; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(1<<attempt) * time.Second
			if c.minInterval == 0 { // tester
				backoff = 0
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff):
			}
		}
		body, retry, err := c.once(ctx, u.String(), maxBytes)
		if err == nil {
			return body, nil
		}
		lastErr = err
		if !retry {
			return nil, err
		}
	}
	return nil, fmt.Errorf("gav upp efter %d försök: %w", c.retries+1, lastErr)
}

func (c *Client) once(ctx context.Context, u string, maxBytes int64) ([]byte, bool, error) {
	if err := c.wait(ctx); err != nil {
		return nil, false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, true, fmt.Errorf("GET %s: %w", u, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusNotFound:
		return nil, false, fmt.Errorf("GET %s: %w", u, errNotFound)
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 && s <= 120 {
			time.Sleep(time.Duration(s) * time.Second)
		}
		return nil, true, fmt.Errorf("GET %s: status %d", u, resp.StatusCode)
	default:
		return nil, false, fmt.Errorf("GET %s: status %d", u, resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return nil, false, fmt.Errorf("GET %s: svaret är %d byte, gränsen är %d", u, resp.ContentLength, maxBytes)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, true, fmt.Errorf("GET %s: %w", u, err)
	}
	if int64(len(body)) > maxBytes {
		return nil, false, fmt.Errorf("GET %s: svaret överstiger %d byte", u, maxBytes)
	}
	return body, false, nil
}
