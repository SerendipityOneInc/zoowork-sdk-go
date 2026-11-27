package e2e

import (
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	zoowork "github.com/SerendipityOneInc/zoowork-sdk-go"
	"github.com/SerendipityOneInc/zoowork-sdk-go/internal/smoke"
)

var stagingProjectKey = regexp.MustCompile(`^zwp_live_[A-Za-z0-9_-]{43}$`)

func TestStagingProject(t *testing.T) {
	if os.Getenv("ZOOWORK_RUN_STAGING_E2E") != "1" {
		t.Skip("set ZOOWORK_RUN_STAGING_E2E=1 for the authorized staging run")
	}
	base := os.Getenv("ZOOWORK_STAGING_BASE_URL")
	parsed, err := url.Parse(base)
	production, _ := url.Parse(zoowork.DefaultBaseURL)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" ||
		strings.EqualFold(parsed.Hostname(), production.Hostname()) || strings.TrimRight(parsed.Path, "/") != "/service/v1" {
		t.Fatal("set ZOOWORK_STAGING_BASE_URL to the distinct staging HTTPS /service/v1 endpoint")
	}
	key := os.Getenv("ZOOWORK_STAGING_API_KEY")
	if !stagingProjectKey.MatchString(key) {
		t.Fatal("set ZOOWORK_STAGING_API_KEY to a staging Platform Project API key")
	}
	client, err := zoowork.NewClient(zoowork.Config{BaseURL: base, APIKey: key})
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	if err := smoke.Run(ctx, client, io.Discard); err != nil {
		// Keep server messages, prompts and replies out of E2E logs.
		var apiErr *zoowork.Error
		if errors.As(err, &apiErr) {
			t.Fatalf("staging smoke failed (HTTP %d); inspect the Project's Agent list for a go-sdk-quickstart Agent", apiErr.Status)
		}
		t.Fatal("staging smoke or cleanup did not complete; inspect the Project's Agent list for a go-sdk-quickstart Agent")
	}
}
