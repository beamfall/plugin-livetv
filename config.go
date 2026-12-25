package livetv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
)

// Fetcher fetches one document through the host's egress gate. Its method
// matches core's SSRF-guarded, size-capped document fetch: the host vets the
// address and every redirect, refuses non-public addresses, reads at most
// maxBytes and calls admit before each request. The plugin opens no network
// connection of its own.
type Fetcher interface {
	FetchDocumentLimited(ctx context.Context, rawURL string, headers map[string]string, maxBytes int64, admit func() error) ([]byte, *url.URL, error)
}

// Config configures one live Library's sources. The addresses and header
// values may carry credentials: Config redacts them under every fmt verb,
// encoding/json and log/slog, and the provider never puts them in an error.
type Config struct {
	// PlaylistURL is the http or https address of the M3U playlist.
	PlaylistURL string
	// PlaylistHeaders are request headers for the playlist fetch, such as
	// Authorization. Values are secret.
	PlaylistHeaders map[string]string
	// GuideURL is the http or https address of the XMLTV guide, plain or
	// gzip. Empty uses the first guide address the playlist advertises,
	// fetched without headers.
	GuideURL string
	// GuideHeaders are request headers for the guide fetch. Values are
	// secret.
	GuideHeaders map[string]string
	// Groups keeps only playlist entries whose group matches one of these
	// names, ignoring case. Empty keeps every entry.
	Groups []string
	// MaxTunes is how many viewers the provider allows at once on each
	// Live Source; 0 means no limit.
	MaxTunes int
}

// ErrInvalidConfig reports a Config the provider cannot use. Its text never
// contains an address or header value.
var ErrInvalidConfig = errors.New("livetv: invalid configuration")

// deniedConfigHeaders are lower-case header names the host sets itself or
// that would change request framing or routing.
var deniedConfigHeaders = []string{
	"host", "content-length", "transfer-encoding", "connection",
	"upgrade", "te", "trailer", "keep-alive",
}

// validate checks c without echoing any address or header value.
func (c Config) validate() error {
	if !validDocumentURL(c.PlaylistURL) {
		return fmt.Errorf("%w: the playlist address must be an absolute http or https address", ErrInvalidConfig)
	}
	if c.GuideURL != "" && !validDocumentURL(c.GuideURL) {
		return fmt.Errorf("%w: the guide address must be an absolute http or https address", ErrInvalidConfig)
	}
	if err := validateHeaders(c.PlaylistHeaders, "playlist"); err != nil {
		return err
	}
	if err := validateHeaders(c.GuideHeaders, "guide"); err != nil {
		return err
	}
	if c.MaxTunes < 0 {
		return fmt.Errorf("%w: the tune limit cannot be negative", ErrInvalidConfig)
	}
	return nil
}

// validateHeaders checks header names and values without echoing either.
func validateHeaders(headers map[string]string, document string) error {
	for name, value := range headers {
		lower := strings.ToLower(name)
		switch {
		case !isHeaderToken(name):
			return fmt.Errorf("%w: a %s header name is not a valid token", ErrInvalidConfig, document)
		case strings.HasPrefix(lower, "proxy-") || slices.Contains(deniedConfigHeaders, lower):
			return fmt.Errorf("%w: a %s header name is reserved", ErrInvalidConfig, document)
		case containsControl(value):
			return fmt.Errorf("%w: a %s header value contains a control character", ErrInvalidConfig, document)
		}
	}
	return nil
}

// validDocumentURL reports an absolute http or https address with a host and
// no user information; credentials belong in headers.
func validDocumentURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

// validHTTPSDocumentURL reports an absolute https address with a host and no
// user information. Untrusted playlist guide hints must use HTTPS.
func validHTTPSDocumentURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}

const redacted = "[redacted]"

func redactURL(raw string) string {
	if raw == "" {
		return ""
	}
	return redacted
}

// headerNames returns the sorted header names, never their values.
func headerNames(h map[string]string) []string {
	names := make([]string, 0, len(h))
	for name := range h {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// String describes c with addresses and header values redacted.
func (c Config) String() string {
	return fmt.Sprintf("livetv.Config{PlaylistURL: %s, PlaylistHeaders: [%s], GuideURL: %s, GuideHeaders: [%s], Groups: %q, MaxTunes: %d}",
		redactURL(c.PlaylistURL), strings.Join(headerNames(c.PlaylistHeaders), " "),
		redactURL(c.GuideURL), strings.Join(headerNames(c.GuideHeaders), " "), c.Groups, c.MaxTunes)
}

// Format writes String for every fmt verb and flag.
func (c Config) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(c.String())) }

// MarshalJSON encodes c with addresses and header values redacted.
func (c Config) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		PlaylistURL     string
		PlaylistHeaders []string
		GuideURL        string
		GuideHeaders    []string
		Groups          []string
		MaxTunes        int
	}{redactURL(c.PlaylistURL), headerNames(c.PlaylistHeaders), redactURL(c.GuideURL), headerNames(c.GuideHeaders), c.Groups, c.MaxTunes})
}

// LogValue logs c with addresses and header values redacted.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("PlaylistURL", redactURL(c.PlaylistURL)),
		slog.Any("PlaylistHeaders", headerNames(c.PlaylistHeaders)),
		slog.String("GuideURL", redactURL(c.GuideURL)),
		slog.Any("GuideHeaders", headerNames(c.GuideHeaders)),
		slog.Any("Groups", c.Groups),
		slog.Int("MaxTunes", c.MaxTunes),
	)
}

// fetchError reports a failed fetch without the host's error text, which can
// name the address. The cause stays reachable through errors.Is and As.
type fetchError struct {
	document string
	cause    error
}

func (e *fetchError) Error() string { return "livetv: fetching the " + e.document + " failed" }
func (e *fetchError) Unwrap() error { return e.cause }

// fetch gets one document through the host, returning ctx's error when it
// ended and a redacted error otherwise.
func fetch(ctx context.Context, f Fetcher, document, rawURL string, headers map[string]string, maxBytes int64) ([]byte, error) {
	data, _, err := f.FetchDocumentLimited(ctx, rawURL, headers, maxBytes, ctx.Err)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, &fetchError{document: document, cause: err}
	}
	if int64(len(data)) > maxBytes {
		return nil, &fetchError{document: document, cause: errTooLarge}
	}
	return data, nil
}

var errTooLarge = errors.New("livetv: document exceeds its size cap")
