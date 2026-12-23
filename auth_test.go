package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
	"golang.org/x/oauth2"
)

func TestBrowserLogin(t *testing.T) {
	keyring.MockInit()
	t.Setenv("LAYERS_CLIENT_ID", "")
	t.Setenv("LAYERS_TOKEN", "")
	challenge := make(chan string, 1)
	revoked := make(chan bool, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /oauth/token":
			if r.FormValue("client_id") != cliClientID || r.FormValue("code") != "test-code" || r.FormValue("client_secret") != "" || r.FormValue("redirect_uri") != callback || oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != <-challenge {
				t.Error("bad PKCE exchange")
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, "{\"access_token\":\"test-access\",\"refresh_token\":\"test-refresh\",\"expires_in\":3600}")
		case "GET /api/v1/stores":
			if r.Header.Get("Authorization") != "Bearer test-access" {
				t.Error("wrong bearer")
			}
			fmt.Fprint(w, `{"data":[{"shop_domain":"demo.myshopify.com"}]}`)
		case "DELETE /api/v1/session":
			revoked <- r.Header.Get("Authorization") == "Bearer test-access"
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	t.Setenv("LAYERS_API_URL", server.URL)
	c, err := newClient()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c.loginStore = "Demo.myshopify.com"
	err = c.loginWithBrowser(ctx, func(address string) {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		if u.Fragment != "store=demo" || q.Has("store") || u.Path != "/oauth/authorize" || q.Get("client_id") != cliClientID || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" || q.Get("scope") != strings.Join(functionScopes, " ") {
			t.Fatal("invalid authorization URL")
		}
		challenge <- q.Get("code_challenge")
		for _, state := range []string{"invalid", q.Get("state")} {
			res, err := c.http.Get(q.Get("redirect_uri") + "?code=test-code&state=" + state)
			if err != nil {
				t.Fatal(err)
			}
			body, readErr := io.ReadAll(res.Body)
			res.Body.Close()
			success := state == q.Get("state")
			if readErr != nil || strings.Contains(string(body), "test-code") || strings.Contains(string(body), "window.close()") != success || strings.Contains(string(body), "You can close this tab") != success {
				t.Fatal("unexpected callback page")
			}
			if (res.StatusCode == 200) != (state == q.Get("state")) {
				t.Fatal("invalid callback status")
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if token, err := c.token(ctx); err != nil || token != "test-access" {
		t.Fatal("login was not persisted")
	}
	t.Setenv("LAYERS_TOKEN", "ci-token")
	if err = c.logout(ctx); err != nil || !<-revoked {
		t.Fatal("failed to revoke browser login")
	}
	if s, err := c.load(); err != nil || s.Token != nil {
		t.Fatal("credential remained after logout")
	}
}

func TestMissingStorePreservesLogin(t *testing.T) {
	keyring.MockInit()
	revoked := make(chan bool, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /oauth/token":
			fmt.Fprint(w, `{"access_token":"new"}`)
		case "GET /api/v1/stores":
			fmt.Fprint(w, `{"data":[{"shop_domain":"other.myshopify.com"}]}`)
		case "DELETE /api/v1/session":
			revoked <- r.Header.Get("Authorization") == "Bearer new"
			w.WriteHeader(204)
		default:
			t.Error("unexpected path")
		}
	}))
	defer srv.Close()
	c := client{http: srv.Client(), origin: srv.URL, loginStore: "demo"}
	if err := c.save(session{Token: &oauth2.Token{AccessToken: "old"}}); err != nil {
		t.Fatal(err)
	}
	err := c.completeLogin(context.Background(), c.config(), "code", "verifier")
	if err == nil || !strings.Contains(err.Error(), "was not authorized") || len(revoked) != 1 || !<-revoked {
		t.Fatalf("expected revocation: %v", err)
	}
	if s, err := c.load(); err != nil || s.Token == nil || s.Token.AccessToken != "old" {
		t.Fatal("previous login lost")
	}
}
