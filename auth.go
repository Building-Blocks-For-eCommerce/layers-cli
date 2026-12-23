package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/zalando/go-keyring"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

const callback = "http://127.0.0.1:48762/callback"
const keyService = "layers-management-cli"
const cliClientID = "d6e44e6c-5ff5-47c5-80f5-bbf698c259ae"

var functionScopes = []string{"functions:read", "functions:write", "functions:release"}

type session struct {
	Token *oauth2.Token
}

type client struct {
	origin      string
	http        *http.Client
	tokens      oauth2.TokenSource
	interactive bool
	loginStore  string
}

func newClient() (*client, error) {
	origin := strings.TrimRight(os.Getenv("LAYERS_API_URL"), "/")
	if origin == "" {
		origin = "https://app.uselayers.com"
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && u.Hostname() == "127.0.0.1")) {
		return nil, errors.New("LAYERS_API_URL must be an HTTPS origin")
	}
	return &client{origin: origin, http: &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (c *client) load() (session, error) {
	var s session
	raw, err := keyring.Get(keyService, c.origin)
	if errors.Is(err, keyring.ErrNotFound) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("OS credential store unavailable: %w", err)
	}
	err = json.Unmarshal([]byte(raw), &s)
	return s, err
}

func (c *client) save(s session) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return keyring.Set(keyService, c.origin, string(raw))
}

func (c *client) config() oauth2.Config {
	return oauth2.Config{ClientID: cliClientID, RedirectURL: callback, Scopes: functionScopes, Endpoint: oauth2.Endpoint{AuthURL: c.origin + "/oauth/authorize", TokenURL: c.origin + "/oauth/token", AuthStyle: oauth2.AuthStyleInParams}}
}

func (c *client) login(ctx context.Context) error {
	return c.loginWithBrowser(ctx, func(address string) {
		opener := "xdg-open"
		if runtime.GOOS == "darwin" {
			opener = "open"
		}
		go exec.CommandContext(ctx, opener, address).Run()
	})
}

func (c *client) loginWithBrowser(ctx context.Context, open func(string)) error {
	if os.Getenv("LAYERS_TOKEN") != "" || os.Getenv("LAYERS_CLIENT_ID") != "" {
		return errors.New("unset LAYERS_TOKEN and LAYERS_CLIENT_ID before browser login")
	}
	if _, err := c.load(); err != nil {
		return err
	}
	if c.loginStore != "" {
		c.loginStore = shopHandle(c.loginStore)
		if !handleRE.MatchString(c.loginStore) {
			return errors.New("use a Shopify handle or myshopify.com domain for --store")
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:48762")
	if err != nil {
		return fmt.Errorf("cannot receive the login callback on port 48762: %w", err)
	}
	defer listener.Close()
	cfg := c.config()
	verifier := oauth2.GenerateVerifier()
	var entropy [32]byte
	if _, err = rand.Read(entropy[:]); err != nil {
		return err
	}
	state := hex.EncodeToString(entropy[:])
	result := make(chan error, 1)
	var claimed atomic.Bool
	// Limit the wait for consent only. A callback that claims the login in
	// time gets the HTTP client's full exchange timeout.
	timer := time.AfterFunc(3*time.Minute, func() {
		if claimed.CompareAndSwap(false, true) {
			result <- errors.New("login timed out")
		}
	})
	defer timer.Stop()
	srv := http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != "GET" || r.Host != listener.Addr().String() || r.URL.Path != "/callback" || q.Get("state") != state {
			http.Error(w, "Invalid callback", 400)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !claimed.CompareAndSwap(false, true) {
			http.Error(w, "Already received", http.StatusConflict)
			return
		}
		err := c.completeLogin(ctx, cfg, q.Get("code"), verifier)
		if err != nil {
			http.Error(w, "Sign-in failed. Return to the terminal and retry.", http.StatusBadRequest)
		} else {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
			fmt.Fprint(w, `<!doctype html><meta charset="utf-8"><title>Layers CLI</title><p>Signed in to Layers CLI. You can close this tab.</p><script>history.replaceState(null,"","/callback");window.close()</script>`)
		}
		result <- err
	})}
	go srv.Serve(listener)
	defer srv.Close()
	address := cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))
	if c.loginStore != "" {
		address += "#store=" + url.QueryEscape(c.loginStore)
	}
	fmt.Fprintln(os.Stderr, "Complete login in your browser\n"+address)
	open(address)
	select {
	case err := <-result:
		// Let net/http flush the browser page before closing the listener.
		drain, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		_ = srv.Shutdown(drain)
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *client) completeLogin(ctx context.Context, cfg oauth2.Config, code, verifier string) error {
	if code == "" {
		return errors.New("authorization declined")
	}
	token, err := cfg.Exchange(context.WithValue(ctx, oauth2.HTTPClient, c.http), code, oauth2.VerifierOption(verifier))
	if err != nil {
		return errors.New("OAuth code exchange failed, run layers auth login again")
	}
	if c.loginStore != "" {
		if err := c.verifyStore(ctx, token.AccessToken); err != nil {
			if revokeErr := c.revoke(ctx, token.AccessToken); revokeErr != nil {
				return fmt.Errorf("%w (could not confirm revocation of the new session)", err)
			}
			return err
		}
	}
	return c.save(session{Token: token})
}

func (c *client) logout(ctx context.Context) error {
	s, err := c.load()
	if err != nil {
		return err
	}
	if s.Token == nil {
		return nil
	}
	// Revoke only this browser session, never ambient CI credentials.
	token, refreshErr := c.browserToken(context.WithValue(ctx, oauth2.HTTPClient, c.http), s)
	var revokeErr error
	if refreshErr == nil {
		revokeErr = c.revoke(ctx, token)
	}
	if err = keyring.Delete(keyService, c.origin); err != nil {
		return err
	}
	if revokeErr != nil || refreshErr != nil {
		return errors.New("local session cleared, could not confirm remote revocation")
	}
	return nil
}

func (c *client) token(ctx context.Context) (string, error) {
	if token := os.Getenv("LAYERS_TOKEN"); token != "" {
		return token, nil
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, c.http)
	if id := os.Getenv("LAYERS_CLIENT_ID"); id != "" {
		if os.Getenv("LAYERS_CLIENT_SECRET") == "" {
			return "", errors.New("set LAYERS_CLIENT_SECRET")
		}
		if c.tokens == nil {
			cfg := clientcredentials.Config{ClientID: id, ClientSecret: os.Getenv("LAYERS_CLIENT_SECRET"), TokenURL: c.origin + "/oauth/token", AuthStyle: oauth2.AuthStyleInParams, Scopes: functionScopes}
			c.tokens = cfg.TokenSource(ctx)
		}
		t, err := c.tokens.Token()
		if err != nil {
			return "", errors.New("service account login failed")
		}
		return t.AccessToken, nil
	}
	s, err := c.load()
	if err != nil {
		return "", err
	}
	if s.Token != nil {
		return c.browserToken(ctx, s)
	}
	if !c.interactive {
		return "", errors.New("run layers auth login first")
	}
	if err := c.login(ctx); err != nil {
		return "", err
	}
	s, err = c.load()
	if err != nil || s.Token == nil {
		return "", errors.New("could not load the new login from your credential store")
	}
	return c.browserToken(ctx, s)
}

func (c *client) browserToken(ctx context.Context, s session) (string, error) {
	cfg := c.config()
	t, err := cfg.TokenSource(ctx, s.Token).Token()
	if err != nil {
		return "", errors.New("session expired, run layers login")
	}
	if t != s.Token {
		s.Token = t
		if err = c.save(s); err != nil {
			return "", err
		}
	}
	return t.AccessToken, nil
}

func (c *client) request(ctx context.Context, path string, payload, out any) error {
	token, err := c.token(ctx)
	if err != nil {
		return err
	}
	return c.requestWithToken(ctx, token, path, payload, out)
}
func (c *client) requestWithToken(ctx context.Context, token, path string, payload, out any) error {
	method := "GET"
	var body []byte
	if payload != nil {
		method = "POST"
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.origin+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct{ Message string }
		_ = json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&e)
		return fmt.Errorf("%s %s: %s %s", method, path, resp.Status, e.Message)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out)
}

func (c *client) revoke(ctx context.Context, token string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.origin+"/api/v1/session", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return errors.New("server rejected logout")
	}
	return nil
}
