package zoowork

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientConfigAndAuthorization(t *testing.T) {
	t.Setenv("ZOOWORK_API_KEY", "configured-by-env")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		got := request.Header.Get("Authorization")
		want := map[string]string{"/env/models": "configured-by-env", "/explicit/models": "explicit-service"}[request.URL.Path]
		if want == "" || got != "Bearer "+want {
			t.Errorf("unexpected request %s or Authorization header", request.URL.Path)
		}
		w.Write([]byte(`{"models":[]}`))
	}))
	defer server.Close()
	t.Setenv("ZOOWORK_BASE_URL", server.URL+"/env/")
	for _, config := range []Config{
		{},
		{BaseURL: server.URL + "/explicit///", APIKey: "overridden", Auth: &Auth{ServiceToken: "explicit-service"}},
	} {
		client, err := NewClient(config)
		if err != nil {
			t.Fatal(err)
		}
		defer client.CloseIdleConnections()
		if _, err = client.ListModels(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := NewClient(Config{BaseURL: "https://example.test/svc?query=value"}); err == nil {
		t.Fatal("accepted a base URL with a query")
	}
}

func TestClientDoesNotFollowRedirectByDefault(t *testing.T) {
	redirected := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		t.Error("ZooWork credential was redirected to a second endpoint")
		w.WriteHeader(http.StatusOK)
	}))
	defer redirected.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		http.Redirect(w, request, redirected.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	for _, httpClient := range []*http.Client{nil, source.Client()} {
		client, err := NewClient(Config{BaseURL: source.URL, APIKey: "synthetic", HTTPClient: httpClient})
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.CreateAgent(t.Context(), Object{"resource": Object{"name": "redirect-test"}}, "operation")
		var apiErr *Error
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusTemporaryRedirect {
			t.Fatalf("expected a redirect response error, got %v", err)
		}
	}
}
