package identity

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/AzureAD/microsoft-authentication-library-for-go/apps/cache"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/keychain"
	"github.com/libre-devops/ldo-go-cli/internal/core/secretcommand"
	"github.com/libre-devops/ldo-go-cli/internal/core/tokenstore"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/commandfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/keychainfake"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
)

const (
	tenant = "11111111-1111-1111-1111-111111111111"
	client = "55555555-5555-5555-5555-555555555555"
)

func profile(auth string) microsoft.Profile {
	return microsoft.Profile{Name: "p", TenantID: tenant, Cloud: microsoft.Public, Auth: auth, ClientID: client, TokenCache: "memory"}
}

func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

// login is a fake Entra ID: instance discovery, the tenant's metadata, a device code and
// the token endpoint, which answers with a token for whatever scope was asked.
func login(t *testing.T, tokenRequests *[]string) httpfake.Handler {
	t.Helper()
	base := "https://login.microsoftonline.com/"
	return httpfake.Routes(
		httpfake.Route{Match: "GET /common/discovery/instance", Reply: httpfake.JSON(map[string]any{
			"tenant_discovery_endpoint": base + tenant + "/v2.0/.well-known/openid-configuration",
			"metadata": []any{map[string]any{"preferred_network": "login.microsoftonline.com",
				"preferred_cache": "login.windows.net", "aliases": []any{"login.microsoftonline.com"}}},
		})},
		httpfake.Route{Match: "GET /", Func: func(r *http.Request) httpfake.Reply {
			segment := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")[0]
			return httpfake.JSON(map[string]any{
				"token_endpoint":                base + segment + "/oauth2/v2.0/token",
				"authorization_endpoint":        base + segment + "/oauth2/v2.0/authorize",
				"device_authorization_endpoint": base + segment + "/oauth2/v2.0/devicecode",
				"issuer":                        base + segment + "/v2.0",
			})
		}},
		httpfake.Route{Match: "POST /", Func: func(r *http.Request) httpfake.Reply {
			_ = r.ParseForm()
			if strings.HasSuffix(r.URL.Path, "/devicecode") {
				return httpfake.JSON(map[string]any{"device_code": "dc", "user_code": "ABC123",
					"verification_uri": "https://microsoft.com/devicelogin", "expires_in": 900, "interval": 1,
					"message": "To sign in, enter the code ABC123"})
			}
			*tokenRequests = append(*tokenRequests, r.URL.Path+" "+r.PostForm.Get("grant_type")+" "+r.PostForm.Get("scope"))
			info := base64.RawURLEncoding.EncodeToString([]byte(`{"uid":"u1","utid":"` + tenant + `"}`))
			return httpfake.JSON(map[string]any{"access_token": "token-for-" + r.PostForm.Get("scope"), "expires_in": 3600,
				"token_type": "Bearer", "refresh_token": "refresh", "client_info": info, "scope": r.PostForm.Get("scope"),
				"id_token": idToken()})
		}},
	)
}

func idToken() string {
	claims, _ := json.Marshal(map[string]any{"tid": tenant, "oid": "u1", "preferred_username": "ana@corp.example",
		"iss": "https://login.microsoftonline.com/" + tenant + "/v2.0", "aud": AzureCLIClientID,
		"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nbf": time.Now().Unix(), "sub": "s"})
	encode := base64.RawURLEncoding.EncodeToString
	return encode([]byte(`{"alg":"none"}`)) + "." + encode(claims) + ".x"
}

func TestAClientSecretGetsATokenPurelyInGo(t *testing.T) {
	var requests []string
	httpClient, _ := httpfake.Client(login(t, &requests))
	provider, err := For(profile("client-secret"), Options{HTTPClient: httpClient, Getenv: env(map[string]string{SecretVariable: "s"})})
	if err != nil {
		t.Fatal(err)
	}
	token, err := provider.GetToken(context.Background(), "https://graph.microsoft.com", tenant)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token.Token, "token-for-https://graph.microsoft.com/.default") || token.TenantID != tenant {
		t.Errorf("%q %+v", token.Token, token)
	}
	if len(requests) != 1 || !strings.Contains(requests[0], "client_credentials") {
		t.Errorf("%v", requests)
	}
}

func TestAClientSecretMustBeInTheEnvironment(t *testing.T) {
	_, err := For(profile("client-secret"), Options{Getenv: env(nil)})
	if !errs.Is(err, errs.Auth) || !strings.Contains(errs.HintOf(err), SecretVariable) {
		t.Errorf("%v", err)
	}
}

func TestAClientSecretCanComeFromTheKeychainTheProfileNames(t *testing.T) {
	var requests []string
	httpClient, _ := httpfake.Client(login(t, &requests))
	kept := keychainfake.New(map[string]string{"soc-app": "s"})
	opts := Options{HTTPClient: httpClient, Getenv: env(nil), Keychain: func(keychain.Options) keychain.Store { return kept }}
	app := profile("client-secret")
	app.ClientSecretKeychain = "soc-app"
	provider, err := For(app, opts)
	if err != nil {
		t.Fatal(err)
	}
	if token, err := provider.GetToken(context.Background(), "https://graph.microsoft.com", tenant); err != nil || token.Token == "" {
		t.Error(token, err)
	}
	delete(kept.Saved, "soc-app")
	if _, err := For(app, opts); !errs.Is(err, errs.Auth) || !strings.Contains(err.Error(), `no secret is saved as "soc-app"`) {
		t.Error(err)
	}
	opts.Getenv, kept.Asked = env(map[string]string{SecretVariable: "s"}), nil
	if _, err := For(app, opts); err != nil || len(kept.Asked) > 0 {
		t.Error(err, kept.Asked)
	}
}

func TestAClientSecretCanComeFromTheCommandTheProfileGives(t *testing.T) {
	var sent string
	requests := &[]string{}
	answer := login(t, requests)
	httpClient, _ := httpfake.Client(func(r *http.Request) httpfake.Reply {
		reply := answer(r)
		if secret := r.PostForm.Get("client_secret"); secret != "" {
			sent = secret
		}
		return reply
	})
	opts := Options{HTTPClient: httpClient, Getenv: env(nil)}
	app := profile("client-secret")
	app.ClientSecretCommand = &secretcommand.Command{Setting: "client_secret_command", Words: commandfake.Printing(t, "from the vault"),
		Config: commandfake.OwnConfig(t, "")}
	provider, err := For(app, opts)
	if err != nil {
		t.Fatal(err)
	}
	if token, err := provider.GetToken(context.Background(), "https://graph.microsoft.com", tenant); err != nil || token.Token == "" || sent != "from the vault" {
		t.Errorf("%v %v, with %q", token, err, sent)
	}
	app.ClientSecretCommand.Words = commandfake.Words(t, "fail", "1", "", "it is locked")
	if _, err := For(app, opts); !errs.Is(err, errs.Auth) || !strings.Contains(err.Error(), "client_secret_command gave no secret") {
		t.Error(err)
	}
}

func TestADeviceCodeSignInIsKeptForTheNextCommand(t *testing.T) {
	var requests []string
	httpClient, _ := httpfake.Client(login(t, &requests))
	store := tokenstore.NewMemory()
	var shown []string
	delegated := profile("device-code")
	delegated.ClientID = ""
	provider, err := For(delegated, Options{HTTPClient: httpClient, Store: store, Notify: func(text string) { shown = append(shown, text) }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.GetToken(context.Background(), "https://graph.microsoft.com", tenant); err != nil {
		t.Fatal(err)
	}
	if len(shown) != 1 || !strings.Contains(shown[0], "ABC123") {
		t.Errorf("shown %v", shown)
	}
	if _, kept, _ := store.Load("msal:" + AzureCLIClientID); !kept {
		t.Fatal("the sign-in was not kept")
	}
	// A second command, with a new provider over the same store, signs in silently: the
	// refresh token gets a token for another resource without a device code.
	again, _ := For(delegated, Options{HTTPClient: httpClient, Store: store, Notify: func(text string) { shown = append(shown, text) }})
	token, err := again.GetToken(context.Background(), "https://management.azure.com/", tenant)
	if err != nil {
		t.Fatal(err)
	}
	if len(shown) != 1 || !strings.Contains(token.Token, "management.azure.com") {
		t.Errorf("shown %v, token %v", shown, token)
	}
	if !strings.Contains(requests[len(requests)-1], "refresh_token") {
		t.Errorf("%v", requests)
	}
	signedOut := again.(*Delegated)
	if names, _ := signedOut.SignedIn(context.Background()); len(names) != 1 || names[0] != "ana@corp.example" {
		t.Errorf("signed in %v", names)
	}
	if forgot, err := signedOut.SignOut(context.Background()); err != nil || forgot != 1 {
		t.Errorf("%d %v", forgot, err)
	}
}

// unusable is a store that fails to load or to save, as an encrypted one does while the
// keychain is locked, over what it would otherwise keep.
type unusable struct {
	*tokenstore.Memory
	load, save error
}

func (u *unusable) Load(key string) (string, bool, error) {
	if u.load != nil {
		return "", false, u.load
	}
	return u.Memory.Load(key)
}

func (u *unusable) Save(key, value string) error {
	if u.save != nil {
		return u.save
	}
	return u.Memory.Save(key, value)
}

func TestAStoreThatCannotBeUsedCostsOneSignInAndIsSaidOnce(t *testing.T) {
	locked := errs.Authf("the keychain is locked").WithHint("unlock it")
	for _, test := range []struct {
		name  string
		store *unusable
		said  string
		// kept is what the store is left with.
		kept string
	}{
		{"locked", &unusable{Memory: tokenstore.NewMemory(), load: locked}, "The kept sign-in cannot be used, so this one is for this command alone", "as it was"},
		{"full", &unusable{Memory: tokenstore.NewMemory(), save: locked}, "The sign-in could not be kept for the next command", ""},
	} {
		if test.kept != "" {
			_ = test.store.Memory.Save("msal:"+AzureCLIClientID, test.kept)
		}
		var requests, shown []string
		httpClient, _ := httpfake.Client(login(t, &requests))
		delegated := profile("device-code")
		delegated.ClientID = ""
		provider, err := For(delegated, Options{HTTPClient: httpClient, Store: test.store, Notify: func(text string) { shown = append(shown, text) }})
		if err != nil {
			t.Fatal(err)
		}
		// Two APIs, as a command often needs: one sign-in serves both, kept or not.
		for _, resource := range []string{"https://graph.microsoft.com", "https://management.azure.com/"} {
			if token, err := provider.GetToken(context.Background(), resource, tenant); err != nil || !strings.Contains(token.Token, resource) {
				t.Errorf("%s: %v %v", test.name, token, err)
			}
		}
		said := strings.Join(shown, "\n")
		if len(shown) != 2 || strings.Count(said, "ABC123") != 1 || !strings.Contains(said, test.said+": the keychain is locked. To fix it: unlock it") {
			t.Errorf("%s: shown %q", test.name, shown)
		}
		if kept, _, _ := test.store.Memory.Load("msal:" + AzureCLIClientID); kept != test.kept {
			t.Errorf("%s: %q was kept", test.name, kept)
		}
		// Signing out must not say it did what it did not do.
		if _, err := provider.(*Delegated).SignOut(context.Background()); !errors.Is(err, locked) {
			t.Errorf("%s: signing out gave %v", test.name, err)
		}
	}
}

func TestAnAccessTokenIsNeverKeptSoEachCommandStartsWithANewOne(t *testing.T) {
	var requests []string
	httpClient, _ := httpfake.Client(login(t, &requests))
	store, key := tokenstore.NewMemory(), "msal:"+AzureCLIClientID
	delegated := profile("device-code")
	delegated.ClientID = ""
	for command := 1; command <= 3; command++ {
		provider, _ := For(delegated, Options{HTTPClient: httpClient, Store: store})
		if _, err := provider.GetToken(context.Background(), "https://graph.microsoft.com", tenant); err != nil {
			t.Fatal(err)
		}
		if len(requests) != command {
			t.Errorf("command %d had an old token: %v", command, requests)
		}
		kept, _, _ := store.Load(key)
		if strings.Contains(kept, "token-for-") || !strings.Contains(kept, `"secret":"refresh"`) {
			t.Errorf("command %d kept %s", command, kept)
		}
	}
	if !strings.Contains(requests[1], "refresh_token") || !strings.Contains(requests[2], "refresh_token") {
		t.Error(requests)
	}
	// One that an earlier version kept is not used either.
	_ = store.Save(key, `{"AccessToken":{"a":{"secret":"old"}},"RefreshToken":{"r":{"secret":"good"}}}`)
	given := &received{}
	if err := (&storeCache{store: store, key: key}).Replace(context.Background(), given, cache.ReplaceHints{}); err != nil {
		t.Fatal(err)
	}
	if text := string(*given); strings.Contains(text, "old") || !strings.Contains(text, "good") {
		t.Error(text)
	}
}

// received is what a cache was given to read.
type received []byte

func (r *received) Unmarshal(text []byte) error {
	*r = text
	return nil
}

func TestADamagedSignInIsReplacedAndCanBeForgotten(t *testing.T) {
	var requests, shown []string
	httpClient, _ := httpfake.Client(login(t, &requests))
	store, key := tokenstore.NewMemory(), "msal:"+AzureCLIClientID
	delegated := profile("device-code")
	delegated.ClientID = ""
	opts := Options{HTTPClient: httpClient, Store: store, Notify: func(text string) { shown = append(shown, text) }}
	_ = store.Save(key, `{"RefreshToken": "cut sho`)
	provider, _ := For(delegated, opts)
	if _, err := provider.GetToken(context.Background(), "https://graph.microsoft.com", tenant); err != nil {
		t.Fatal(err)
	}
	if said := strings.Join(shown, " "); strings.Count(said, "is damaged") != 1 || strings.Count(said, "ABC123") != 1 {
		t.Error(shown)
	}
	again, _ := For(delegated, opts)
	if names, err := again.(*Delegated).SignedIn(context.Background()); err != nil || len(names) != 1 {
		t.Error(names, err)
	}
	_ = store.Save(key, "not even JSON")
	if _, err := again.(*Delegated).SignOut(context.Background()); err != nil {
		t.Error(err)
	}
	if kept, found, _ := store.Load(key); found {
		t.Errorf("%q was kept", kept)
	}
}

func TestStoppingACommandAtTheKeychainIsNoFailureOfTheKeychain(t *testing.T) {
	var requests, shown []string
	httpClient, _ := httpfake.Client(login(t, &requests))
	stopped, stop := context.WithCancel(context.Background())
	stop()
	provider, _ := For(profile("device-code"), Options{HTTPClient: httpClient, Store: &unusable{Memory: tokenstore.NewMemory(), load: context.Canceled},
		Notify: func(text string) { shown = append(shown, text) }})
	if _, err := provider.GetToken(stopped, "https://graph.microsoft.com", tenant); err == nil || len(shown) > 0 {
		t.Error(shown, err)
	}
}

// refusing is login, with the token endpoint refusing a scope that names api, as Entra
// words it.
func refusing(t *testing.T, requests *[]string, api, description string) httpfake.Handler {
	t.Helper()
	usual := login(t, requests)
	return func(r *http.Request) httpfake.Reply {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/token") {
			_ = r.ParseForm()
			if strings.Contains(r.PostForm.Get("scope"), api) {
				return httpfake.Status(400, map[string]any{"error": "invalid_grant", "error_description": description})
			}
		}
		return usual(r)
	}
}

func TestAnAPITheAppMayNotUseKeepsTheSignInAndAsksForNoOther(t *testing.T) {
	var requests, shown []string
	httpClient, _ := httpfake.Client(refusing(t, &requests, "management.azure.com",
		"AADSTS65001: The user or administrator has not consented to use it. Trace ID: 1\r\nTimestamp: 2"))
	provider, err := For(profile("device-code"), Options{HTTPClient: httpClient, Store: tokenstore.NewMemory(),
		Notify: func(text string) { shown = append(shown, text) }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.GetToken(context.Background(), "https://graph.microsoft.com", tenant); err != nil {
		t.Fatal(err)
	}
	_, err = provider.GetToken(context.Background(), "https://management.azure.com/", tenant)
	if err == nil || !strings.Contains(err.Error(), "has no permission for https://management.azure.com/") ||
		!strings.Contains(errs.HintOf(err), "administrator consent") {
		t.Fatalf("%v, hint %q", err, errs.HintOf(err))
	}
	if len(shown) != 1 {
		t.Errorf("asked to sign in again: %v", shown)
	}
	if names, _ := provider.(*Delegated).SignedIn(context.Background()); len(names) != 1 {
		t.Errorf("the sign-in was not kept: %v", names)
	}
}

func TestARefusedSignInSaysWhatEntraSaid(t *testing.T) {
	for description, want := range map[string]string{
		"AADSTS50076: You must use multi-factor authentication.":        "multi-factor authentication is now required",
		"AADSTS7000218: The request must contain a secret. Trace ID: 1": "sign-in failed: AADSTS7000218: The request must contain a secret.",
	} {
		var requests []string
		httpClient, _ := httpfake.Client(refusing(t, &requests, "graph.microsoft.com", description))
		provider, err := For(profile("device-code"), Options{HTTPClient: httpClient, Store: tokenstore.NewMemory()})
		if err != nil {
			t.Fatal(err)
		}
		_, err = provider.GetToken(context.Background(), "https://graph.microsoft.com", tenant)
		if err == nil || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
}

func TestAWorkloadIdentityReadsItsTokenFile(t *testing.T) {
	var requests []string
	httpClient, _ := httpfake.Client(login(t, &requests))
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("federated\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	provider, err := For(profile("workload-identity"), Options{HTTPClient: httpClient, Getenv: env(map[string]string{TokenFileVariable: path})})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.GetToken(context.Background(), "https://graph.microsoft.com", tenant); err != nil {
		t.Fatal(err)
	}
	if _, err := For(profile("workload-identity"), Options{Getenv: env(nil)}); !errs.Is(err, errs.Auth) {
		t.Errorf("%v", err)
	}
}

func TestGitHubActionsGivesTheFederatedToken(t *testing.T) {
	httpClient, transport := httpfake.Client(func(r *http.Request) httpfake.Reply {
		if r.Header.Get("Authorization") != "Bearer gh" || r.URL.Query().Get("audience") != "api://AzureADTokenExchange" {
			return httpfake.Status(401, nil)
		}
		return httpfake.JSON(map[string]any{"value": "oidc"})
	})
	assertion, err := federatedAssertion(profile("workload-identity"), Options{HTTPClient: httpClient,
		Getenv: env(map[string]string{GitHubURLVariable: "https://token.actions.example.test/?x=1", GitHubTokenVariable: "gh"})})
	if err != nil {
		t.Fatal(err)
	}
	if value, err := assertion(context.Background()); err != nil || value != "oidc" {
		t.Errorf("%q %v (%v)", value, err, transport.Paths())
	}
}

type failing struct{ err error }

func (f failing) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{}, f.err
}

func TestALapsedAzureCLISignInSaysSignInAgain(t *testing.T) {
	provider := &SDK{Credential: failing{errors.New("AADSTS700082: The refresh token has expired")}, Method: "azure-cli"}
	_, err := provider.GetToken(context.Background(), "https://graph.microsoft.com", tenant)
	if !errs.Is(err, errs.Reauth) || !strings.Contains(err.Error(), "went unused") {
		t.Errorf("%v", err)
	}
	missing := &SDK{Credential: failing{errors.New("Azure CLI not found on path")}, Method: "azure-cli"}
	if _, err := missing.GetToken(context.Background(), "x", tenant); !strings.Contains(errs.HintOf(err), "device-code") {
		t.Errorf("%v", err)
	}
	other := &SDK{Credential: failing{errors.New("\n---\nboom\nmore")}, Method: "client-secret"}
	if _, err := other.GetToken(context.Background(), "x", tenant); err == nil || err.Error() != "client-secret: boom" {
		t.Errorf("%v", err)
	}
}

func TestLapseReasons(t *testing.T) {
	if LapseReason("AADSTS50076: MFA") == "" || LapseReason("Please run 'az login'") == "" || LapseReason("AADSTS90002") != "" {
		t.Error("lapse reasons")
	}
}

func TestScopeAndUnknownAuth(t *testing.T) {
	if Scope("https://management.azure.com/") != "https://management.azure.com/.default" {
		t.Error(Scope("https://management.azure.com/"))
	}
	if _, err := For(profile("password"), Options{}); !errs.Is(err, errs.Auth) {
		t.Errorf("%v", err)
	}
}
