package servicenow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/keychain"
	"github.com/libre-devops/ldo-go-cli/internal/core/secretcommand"
	"github.com/libre-devops/ldo-go-cli/internal/core/tokenstore"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/commandfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/keychainfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/snowfake"
)

const key = "servicenow|dev12345.service-now.com|client|dev"

var ctx = context.Background()

// credential is an OAuth credential against instance, and what it showed the person.
func credential(t *testing.T, instance *snowfake.Fake, opts OAuthOptions, secret string) (*OAuth, *[]string, *httpfake.Transport) {
	t.Helper()
	client, transport := httpfake.Client(instance.Handler)
	notices := &[]string{}
	opts.Key, opts.HTTPClient = key, client
	opts.Notify = func(text string) { *notices = append(*notices, text) }
	if opts.SignIn == "" {
		opts.SignIn = "password"
	}
	if opts.Username == "" {
		opts.Username = snowfake.Username
	}
	oauth, err := NewOAuth(OAuthApp{Instance: snowfake.Instance, ClientID: snowfake.ClientID, ClientSecret: secret, RedirectURI: snowfake.Redirect}, opts)
	if err != nil {
		t.Fatal(err)
	}
	return oauth, notices, transport
}

func password(text string) func() (string, error) {
	return func() (string, error) { return text, nil }
}

func TestBasicEncodesTheUsernameAndPasswordAndHidesThem(t *testing.T) {
	basic, err := NewBasic("ana", "p4ss")
	if err != nil || basic.Authorization() != "YW5hOnA0c3M=" || basic.Scheme() != "Basic" {
		t.Fatal(basic, err)
	}
	if token, _ := basic.Source().Token(ctx); token != "YW5hOnA0c3M=" {
		t.Error(token)
	}
	if shown := fmt.Sprintf("%v %#v", basic, basic); strings.Contains(shown, "p4ss") || strings.Contains(shown, "YW5h") {
		t.Error(shown)
	}
	if _, err := NewBasic("ana", ""); err == nil || !strings.Contains(err.Error(), "needs a password") {
		t.Error(err)
	}
	if _, err := NewBasic("", "p4ss"); err == nil || !strings.Contains(err.Error(), "needs a username") {
		t.Error(err)
	}
}

func TestThePasswordGrantSignsInOnceThenTheKeptRefreshTokenServes(t *testing.T) {
	instance := snowfake.New()
	store := tokenstore.NewMemory()
	first, _, _ := credential(t, instance, OAuthOptions{Store: store, Password: password(snowfake.Password)}, snowfake.ClientSecret)
	token, err := first.GetToken(ctx, "", "")
	if err != nil || !instance.Issued(token.Token) || token.Resource != snowfake.Instance || token.TenantID != snowfake.Username {
		t.Fatal(token, err)
	}
	// A new credential, as the next command makes: no password needed now.
	later, _, _ := credential(t, instance, OAuthOptions{Store: store}, snowfake.ClientSecret)
	if token, err := later.GetToken(ctx, "", ""); err != nil || !instance.Issued(token.Token) {
		t.Fatal(err)
	}
	if got := strings.Join(instance.Grants(), ","); got != "password,refresh_token" {
		t.Error(got)
	}
	kept, _, _ := store.Load(key)
	var record map[string]any
	_ = json.Unmarshal([]byte(kept), &record)
	// The secret came from the environment, so only the refresh token is kept.
	if len(record) != 1 || record["refresh_token"] == nil {
		t.Error(kept)
	}
}

func TestWithoutAKeptSignInOrAPasswordItSaysHowToSignIn(t *testing.T) {
	oauth, _, _ := credential(t, snowfake.New(), OAuthOptions{SignInHint: "run ldo-go snow sign-in"}, snowfake.ClientSecret)
	_, err := oauth.GetToken(ctx, "", "")
	if !errs.Is(err, errs.Reauth) || !strings.Contains(err.Error(), "no password") || errs.As(err).Hint != "run ldo-go snow sign-in" {
		t.Error(err)
	}
}

func TestAPasswordCanBeAskedForHidden(t *testing.T) {
	instance := snowfake.New()
	var asked []string
	ask := func(question string, hide bool) (string, error) {
		asked = append(asked, fmt.Sprintf("%s %v", question, hide))
		return snowfake.Password, nil
	}
	oauth, _, _ := credential(t, instance, OAuthOptions{Ask: ask}, snowfake.ClientSecret)
	if _, err := oauth.GetToken(ctx, "", ""); err != nil {
		t.Fatal(err)
	}
	if strings.Join(asked, "|") != "ServiceNow password for ana true" {
		t.Error(asked)
	}
	failing := func(string, bool) (string, error) { return "", errors.New("interrupted") }
	oauth, _, _ = credential(t, instance, OAuthOptions{Ask: failing}, snowfake.ClientSecret)
	if _, err := oauth.GetToken(ctx, "", ""); err == nil || err.Error() != "interrupted" {
		t.Error(err)
	}
}

func TestAClientSecretTypedInIsKeptWithTheSignIn(t *testing.T) {
	instance := snowfake.New()
	store := &tokenstore.File{Path: t.TempDir() + "/sign-ins.json"}
	answer := func(question string, _ bool) (string, error) {
		if strings.Contains(question, "Client secret") {
			return " " + snowfake.ClientSecret + " ", nil
		}
		return snowfake.Password, nil
	}
	oauth, _, _ := credential(t, instance, OAuthOptions{Store: store, Ask: answer}, "")
	if _, err := oauth.GetToken(ctx, "", ""); err != nil {
		t.Fatal(err)
	}
	kept, _, _ := store.Load(key)
	if !strings.Contains(kept, `"client_secret":"`+snowfake.ClientSecret+`"`) {
		t.Error(kept)
	}
	// The next command needs neither the secret nor the password.
	later, _, _ := credential(t, instance, OAuthOptions{Store: store}, "")
	if token, err := later.GetToken(ctx, "", ""); err != nil || !instance.Issued(token.Token) {
		t.Fatal(err)
	}
	// And the secret stays kept when the refresh token turns over.
	kept, _, _ = store.Load(key)
	if !strings.Contains(kept, "client_secret") {
		t.Error(kept)
	}
	nobody, _, _ := credential(t, instance, OAuthOptions{Password: password(snowfake.Password)}, "")
	if _, err := nobody.GetToken(ctx, "", ""); !errs.Is(err, errs.Reauth) || !strings.Contains(err.Error(), "no client secret") {
		t.Error(err)
	}
}

func TestARefusedRefreshTokenIsForgottenAndItSignsInAgain(t *testing.T) {
	instance := snowfake.New()
	store := tokenstore.NewMemory()
	_ = store.Save(key, `{"refresh_token": "revoked"}`)
	oauth, notices, _ := credential(t, instance, OAuthOptions{Store: store, Password: password(snowfake.Password)}, snowfake.ClientSecret)
	if token, err := oauth.GetToken(ctx, "", ""); err != nil || !instance.Issued(token.Token) {
		t.Fatal(err)
	}
	if got := strings.Join(instance.Grants(), ","); got != "refresh_token,password" {
		t.Error(got)
	}
	if !strings.Contains(strings.Join(*notices, "\n"), "refused") {
		t.Error(*notices)
	}
}

var authorizeLink = regexp.MustCompile(`https://\S+/oauth_auth\.do\?\S+`)

func TestTheBrowserSignInUsesPKCEAndThePastedAddress(t *testing.T) {
	instance := snowfake.New()
	var notices *[]string
	var opened []string
	paste := func(string, bool) (string, error) {
		return instance.Approve(authorizeLink.FindString((*notices)[len(*notices)-1]), false)
	}
	oauth, shown, transport := credential(t, instance, OAuthOptions{SignIn: "browser", Ask: paste, HasBrowser: func() bool { return true },
		OpenBrowser: func(link string) error { opened = append(opened, link); return errors.New("no display") }}, snowfake.ClientSecret)
	notices = shown
	token, err := oauth.GetToken(ctx, "", "")
	if err != nil || !instance.Issued(token.Token) {
		t.Fatal(err)
	}
	seen := transport.Seen()
	exchange, _ := url.ParseQuery(seen[len(seen)-1].Body)
	if exchange.Get("grant_type") != "authorization_code" || exchange.Get("redirect_uri") != snowfake.Redirect || exchange.Get("code_verifier") == "" {
		t.Error(exchange)
	}
	if !strings.Contains((*notices)[0], "paste it here") || len(opened) != 1 || !strings.HasPrefix(opened[0], snowfake.Instance+"/oauth_auth.do?") {
		t.Error(*notices, opened)
	}
}

func TestABrowserSignInWithTheWrongAddressOrARefusalFails(t *testing.T) {
	instance := snowfake.New()
	forged := func(string, bool) (string, error) { return snowfake.Redirect + "?code=abc&state=forged", nil }
	oauth, _, _ := credential(t, instance, OAuthOptions{SignIn: "browser", Ask: forged}, snowfake.ClientSecret)
	if _, err := oauth.GetToken(ctx, "", ""); err == nil || !strings.Contains(err.Error(), "state does not match") {
		t.Error(err)
	}
	var notices *[]string
	deny := func(string, bool) (string, error) {
		return instance.Approve(authorizeLink.FindString((*notices)[len(*notices)-1]), true)
	}
	refused, shown, _ := credential(t, instance, OAuthOptions{SignIn: "browser", Ask: deny}, snowfake.ClientSecret)
	notices = shown
	if _, err := refused.GetToken(ctx, "", ""); err == nil || err.Error() != "ServiceNow sign-in failed: access_denied" {
		t.Error(err)
	}
	var codeless *[]string
	noCode := func(string, bool) (string, error) {
		state, _ := url.Parse(authorizeLink.FindString((*codeless)[len(*codeless)-1]))
		return snowfake.Redirect + "?state=" + state.Query().Get("state"), nil
	}
	empty, shown, _ := credential(t, instance, OAuthOptions{SignIn: "browser", Ask: noCode}, snowfake.ClientSecret)
	codeless = shown
	if _, err := empty.GetToken(ctx, "", ""); err == nil || !strings.Contains(err.Error(), "no authorisation code") {
		t.Error(err)
	}
}

func TestABrowserSignInWithNobodyToPasteSaysHowToSignIn(t *testing.T) {
	oauth, _, _ := credential(t, snowfake.New(), OAuthOptions{SignIn: "browser"}, snowfake.ClientSecret)
	if _, err := oauth.GetToken(ctx, "", ""); !errs.Is(err, errs.Reauth) || !strings.Contains(err.Error(), "needs a browser") {
		t.Error(err)
	}
}

func TestAWrongClientSecretOrPasswordIsExplained(t *testing.T) {
	oauth, _, _ := credential(t, snowfake.New(), OAuthOptions{Password: password(snowfake.Password)}, "wrong")
	if _, err := oauth.GetToken(ctx, "", ""); !errs.Is(err, errs.Auth) || !strings.Contains(errs.As(err).Hint, "client id and secret") {
		t.Error(err)
	}
	oauth, _, _ = credential(t, snowfake.New(), OAuthOptions{Password: password("wrong")}, snowfake.ClientSecret)
	if _, err := oauth.GetToken(ctx, "", ""); err == nil || !strings.Contains(errs.As(err).Hint, "username and password") {
		t.Error(err)
	}
	if hint := grantHint("HTTP 500: busy", OAuthApp{}); !strings.Contains(hint, "is active") {
		t.Error(hint)
	}
}

func TestSignInIgnoresTheKeptOneAndSignOutForgetsIt(t *testing.T) {
	instance := snowfake.New()
	store := tokenstore.NewMemory()
	oauth, _, _ := credential(t, instance, OAuthOptions{Store: store, Password: password(snowfake.Password)}, snowfake.ClientSecret)
	if _, err := oauth.GetToken(ctx, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := oauth.SignIn(ctx); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(instance.Grants(), ","); got != "password,password" || !oauth.HasKeptSignIn() {
		t.Error(got)
	}
	kept := profile(func(p *Profile) { p.ClientID = "client" })
	if forgot, err := SignOut(kept, CredentialOptions{Getenv: environment(nil), Store: store}); !forgot || err != nil || oauth.HasKeptSignIn() {
		t.Error("the sign-in was not forgotten", err)
	}
	if shown := fmt.Sprintf("%v %#v", oauth, oauth); strings.Contains(shown, snowfake.ClientSecret) || oauth.Scheme() != "Bearer" || oauth.SignInMethod() != "password" {
		t.Error(shown)
	}
}

func TestTheSourceCachesTheTokenForTheCommand(t *testing.T) {
	instance := snowfake.New()
	oauth, _, _ := credential(t, instance, OAuthOptions{Password: password(snowfake.Password)}, snowfake.ClientSecret)
	source := oauth.Source()
	first, _ := source.Token(ctx)
	second, _ := source.Token(ctx)
	if first != second || len(instance.Grants()) != 1 {
		t.Error(instance.Grants())
	}
	source.Refresh()
	if third, _ := source.Token(ctx); third == first {
		t.Error("the refresh kept the old token")
	}
}

func profile(overrides func(*Profile)) Profile {
	found := Profile{Name: "dev", Instance: snowfake.Instance, Auth: "oauth", SignIn: "browser", RedirectURI: DefaultRedirectURI,
		TokenCache: "memory", PasswordEnv: PasswordEnv, ClientSecretEnv: ClientSecretEnv}
	if overrides != nil {
		overrides(&found)
	}
	return found
}

func environment(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestTheFactoryReadsSecretsFromTheEnvironment(t *testing.T) {
	env := environment(map[string]string{"SNOW_INSTANCE_PASSWORD": snowfake.Password, "SNOW_CLIENT_SECRET": snowfake.ClientSecret})
	basic, err := CredentialFor(profile(func(p *Profile) { p.Auth, p.Username = "basic", "ana" }), CredentialOptions{Getenv: env})
	if _, ok := basic.(*Basic); !ok || err != nil {
		t.Fatal(basic, err)
	}
	made, err := CredentialFor(profile(func(p *Profile) { p.ClientID = snowfake.ClientID }), CredentialOptions{Getenv: env})
	oauth, ok := made.(*OAuth)
	if !ok || err != nil || oauth.App.ClientSecret != snowfake.ClientSecret || oauth.opts.Key != "servicenow|dev12345.service-now.com|"+snowfake.ClientID+"|dev" {
		t.Fatal(made, err)
	}
	fromEnv, _ := CredentialFor(profile(nil), CredentialOptions{Getenv: environment(map[string]string{"SNOW_CLIENT_ID": "env-client"}), Store: tokenstore.NewMemory()})
	if fromEnv.(*OAuth).App.ClientID != "env-client" {
		t.Error(fromEnv)
	}
	if _, err := CredentialFor(profile(func(p *Profile) { p.ClientID, p.TokenCache = "c", "disk" }), CredentialOptions{Getenv: env}); err == nil {
		t.Error("an unknown token cache was taken")
	}
}

func TestTheFactoryReadsSecretsAProfileNamesFromTheKeychain(t *testing.T) {
	kept := keychainfake.New(map[string]string{"snow-dev": snowfake.Password, "snow-app": snowfake.ClientSecret})
	opts := CredentialOptions{Getenv: environment(nil), Keychain: func(keychain.Options) keychain.Store { return kept }}
	basic, err := CredentialFor(profile(func(p *Profile) { p.Auth, p.Username, p.PasswordKeychain = "basic", "ana", "snow-dev" }), opts)
	if want, _ := NewBasic("ana", snowfake.Password); err != nil || basic.(*Basic).Authorization() != want.Authorization() {
		t.Fatal(basic, err)
	}
	instance := snowfake.New()
	opts.HTTPClient, _ = httpfake.Client(instance.Handler)
	made, err := CredentialFor(profile(func(p *Profile) {
		p.Username, p.ClientID, p.SignIn = snowfake.Username, snowfake.ClientID, "password"
		p.PasswordKeychain, p.ClientSecretKeychain = "snow-dev", "snow-app"
	}), opts)
	if err != nil {
		t.Fatal(err)
	}
	// The password is read to sign in with, not before.
	if slices.Contains(kept.Asked[1:], "snow-dev") {
		t.Error(kept.Asked)
	}
	if token, err := made.(*OAuth).GetToken(ctx, "", ""); err != nil || token.Token == "" || strings.Join(instance.Grants(), ",") != "password" {
		t.Error(token, err, instance.Grants())
	}
}

// commanded is a setting that runs words, in your own config file.
func commanded(t *testing.T, setting string, words []string) *secretcommand.Command {
	t.Helper()
	return &secretcommand.Command{Setting: setting, Words: words, Config: commandfake.OwnConfig(t, "")}
}

func TestTheFactoryReadsSecretsFromTheCommandsAProfileGives(t *testing.T) {
	secret := commanded(t, "password_command", commandfake.Printing(t, snowfake.Password))
	app := &secretcommand.Command{Setting: "client_secret_command", Words: commandfake.Printing(t, snowfake.ClientSecret), Config: secret.Config}
	opts := CredentialOptions{Getenv: environment(nil), Store: tokenstore.NewMemory()}
	basic, err := CredentialFor(profile(func(p *Profile) { p.Auth, p.Username, p.PasswordCommand = "basic", "ana", secret }), opts)
	if want, _ := NewBasic("ana", snowfake.Password); err != nil || basic.(*Basic).Authorization() != want.Authorization() {
		t.Fatal(basic, err)
	}
	instance := snowfake.New()
	opts.HTTPClient, _ = httpfake.Client(instance.Handler)
	made, err := CredentialFor(profile(func(p *Profile) {
		p.Username, p.ClientID, p.SignIn = snowfake.Username, snowfake.ClientID, "password"
		p.PasswordCommand, p.ClientSecretCommand = secret, app
	}), opts)
	if err != nil {
		t.Fatal(err)
	}
	if token, err := made.(*OAuth).GetToken(ctx, "", ""); err != nil || token.Token == "" || strings.Join(instance.Grants(), ",") != "password" {
		t.Error(token, err, instance.Grants())
	}
}

func TestThePasswordCommandIsNotRunWhileTheKeptSignInServes(t *testing.T) {
	words := commandfake.Printing(t, snowfake.Password)
	stops, ran := commandfake.Touching(t)
	instance := snowfake.New()
	opts := CredentialOptions{Getenv: environment(map[string]string{"SNOW_CLIENT_SECRET": snowfake.ClientSecret}), Store: tokenstore.NewMemory()}
	opts.HTTPClient, _ = httpfake.Client(instance.Handler)
	for _, printing := range [][]string{words, stops, stops} { // three commands, one after another
		made, err := CredentialFor(profile(func(p *Profile) {
			p.Username, p.ClientID, p.SignIn = snowfake.Username, snowfake.ClientID, "password"
			p.PasswordCommand = commanded(t, "password_command", printing)
		}), opts)
		if err != nil {
			t.Fatal(err)
		}
		if token, err := made.(*OAuth).GetToken(ctx, "", ""); err != nil || token.Token == "" {
			t.Fatal(token, err)
		}
	}
	if got := strings.Join(instance.Grants(), ","); got != "password,refresh_token,refresh_token" {
		t.Error(got)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the command was run")
	}
}

func TestAKeptSignInIsNotForgottenForWantOfTheClientSecret(t *testing.T) {
	// As in a scheduled run without the variable that holds it: nothing was refused.
	instance, store := snowfake.New(), tokenstore.NewMemory()
	if err := store.Save(key, `{"refresh_token": "kept"}`); err != nil {
		t.Fatal(err)
	}
	oauth, notices, _ := credential(t, instance, OAuthOptions{Store: store}, "")
	if _, err := oauth.GetToken(ctx, "", ""); !errs.Is(err, errs.Reauth) || !strings.Contains(err.Error(), "no client secret") {
		t.Error(err)
	}
	if kept, there, err := store.Load(key); err != nil || !there || kept != `{"refresh_token": "kept"}` {
		t.Error(kept, there, err)
	}
	if len(*notices) > 0 || len(instance.Grants()) > 0 {
		t.Error(*notices, instance.Grants())
	}
}

func TestSigningOutReadsNoSecret(t *testing.T) {
	stops, ran := commandfake.Touching(t)
	own := profile(func(p *Profile) {
		p.ClientID = snowfake.ClientID
		p.PasswordCommand, p.ClientSecretCommand = commanded(t, "password_command", stops), commanded(t, "client_secret_command", stops)
	})
	sdk := profile(func(p *Profile) { p.Name, p.SignIn, p.PublicClient = "sdk", "sdk", true })
	for client, signedIn := range map[string]Profile{snowfake.ClientID: own, SDKClientID: sdk} {
		store := tokenstore.NewMemory()
		if err := store.Save("servicenow|"+own.Host()+"|"+client+"|"+signedIn.Name, `{"refresh_token": "kept"}`); err != nil {
			t.Fatal(err)
		}
		opts := CredentialOptions{Getenv: environment(nil), Store: store}
		if forgot, err := SignOut(signedIn, opts); !forgot || err != nil {
			t.Error(signedIn.Name, forgot, err)
		}
		if forgot, err := SignOut(signedIn, opts); forgot || err != nil {
			t.Error(signedIn.Name, forgot, err)
		}
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("a command was run")
	}
	if _, err := SignOut(profile(nil), CredentialOptions{Getenv: environment(nil)}); err == nil || !strings.Contains(err.Error(), "has no OAuth client id") {
		t.Error(err)
	}
}

func TestAnApplicationNeverShowsItsSecret(t *testing.T) {
	app := OAuthApp{Instance: snowfake.Instance, ClientID: snowfake.ClientID, ClientSecret: snowfake.ClientSecret, RedirectURI: snowfake.Redirect}
	if shown := fmt.Sprintf("%v %+v %#v %v", app, app, app, &app); strings.Contains(shown, snowfake.ClientSecret) {
		t.Error(shown)
	}
}

func TestAKeychainOutOfReachIsAnErrorAndNobodyIsAskedInstead(t *testing.T) {
	kept := keychainfake.New(nil)
	opts := CredentialOptions{Getenv: environment(nil), Keychain: func(keychain.Options) keychain.Store { return kept },
		Store: tokenstore.NewMemory(), Ask: func(question string, _ bool) (string, error) {
			t.Errorf("%q was asked", question)
			return "", nil
		}}
	secretNamed := func(p *Profile) { p.ClientID, p.ClientSecretKeychain = "c", "snow-app" }
	passwordNamed := func(p *Profile) {
		p.ClientID, p.Username, p.SignIn, p.PasswordKeychain = "c", "ana", "password", "snow-dev"
	}
	for _, locked := range []error{nil, errs.Authf("it is locked")} {
		kept.Err = locked
		want := "it is locked"
		if locked == nil {
			want = "no secret is saved as"
		}
		if _, err := CredentialFor(profile(secretNamed), opts); !errs.Is(err, errs.Auth) || !strings.Contains(err.Error(), want) {
			t.Error(err)
		}
		made, err := CredentialFor(profile(passwordNamed), opts)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := made.(*OAuth).GetToken(ctx, "", ""); !errs.Is(err, errs.Auth) || !strings.Contains(err.Error(), want) {
			t.Error(err)
		}
	}
}

func TestTheFactorySaysWhatIsMissing(t *testing.T) {
	for _, test := range []struct {
		change  func(*Profile)
		env     map[string]string
		message string
	}{
		{func(p *Profile) { p.Auth = "basic" }, map[string]string{"SNOW_INSTANCE_PASSWORD": "x"}, "has no username"},
		{func(p *Profile) { p.Auth, p.Username = "basic", "ana" }, nil, "needs a password"},
		{nil, nil, "has no OAuth client id"},
		{nil, nil, `Or sign_in = "sdk"`},
		{func(p *Profile) { p.ClientID, p.SignIn = "c", "password" }, nil, "has no username"},
	} {
		_, err := CredentialFor(profile(test.change), CredentialOptions{Getenv: environment(test.env), Store: tokenstore.NewMemory()})
		if !errs.Is(err, errs.Auth) || !strings.Contains(err.Error()+" "+errs.As(err).Hint, test.message) {
			t.Errorf("%s: %v", test.message, err)
		}
	}
}

// lockedStore is a store whose reading or writing fails, as a locked keychain's does.
type lockedStore struct {
	*tokenstore.Memory
	reading, writing bool
}

var errLocked = errs.Authf("the keychain is locked").WithHint("unlock it")

func (s lockedStore) Load(key string) (string, bool, error) {
	if s.reading {
		return "", false, errLocked
	}
	return s.Memory.Load(key)
}

func (s lockedStore) Save(key, value string) error {
	if s.writing {
		return errLocked
	}
	return s.Memory.Save(key, value)
}

func TestAStoreThatFailsIsReportedOnceAndTheSignInStillWorks(t *testing.T) {
	for _, test := range []struct {
		store lockedStore
		said  string
	}{
		{lockedStore{reading: true}, "The kept ServiceNow sign-in cannot be used, so this one is for this command alone"},
		{lockedStore{writing: true}, "The ServiceNow sign-in could not be kept for the next command"},
	} {
		const kept = `{"refresh_token": "as it was"}`
		test.store.Memory = tokenstore.NewMemory()
		_ = test.store.Memory.Save(key, kept)
		oauth, notices, _ := credential(t, snowfake.New(), OAuthOptions{Store: test.store, Password: password(snowfake.Password)}, snowfake.ClientSecret)
		if token, err := oauth.SignIn(ctx); err != nil || token.Token == "" {
			t.Fatal(err)
		}
		if want := test.said + ": the keychain is locked. To fix it: unlock it"; len(*notices) != 1 || (*notices)[0] != want {
			t.Errorf("%q, not %q", *notices, want)
		}
		// What was there is left alone, and is not passed off as this sign-in.
		if left, _, _ := test.store.Memory.Load(key); left != kept || oauth.HasKeptSignIn() {
			t.Errorf("%s: %q is left, and it is kept: %v", test.said, left, oauth.HasKeptSignIn())
		}
	}
}

func TestADamagedKeptSignInIsTreatedAsNone(t *testing.T) {
	for _, kept := range []string{"not json", `["a list"]`, `{"refresh_token": 5}`} {
		store := tokenstore.NewMemory()
		_ = store.Save(key, kept)
		oauth, _, _ := credential(t, snowfake.New(), OAuthOptions{Store: store, Password: password(snowfake.Password)}, snowfake.ClientSecret)
		if oauth.HasKeptSignIn() {
			t.Errorf("%s: kept", kept)
		}
		if _, err := oauth.GetToken(ctx, "", ""); err != nil {
			t.Errorf("%s: %v", kept, err)
		}
	}
}

func TestATokenResponseWithoutATokenIsAnError(t *testing.T) {
	instance := snowfake.New()
	instance.NoAccessToken = true
	oauth, _, _ := credential(t, instance, OAuthOptions{Password: password(snowfake.Password)}, snowfake.ClientSecret)
	if _, err := oauth.GetToken(ctx, "", ""); err == nil || !strings.Contains(err.Error(), "no access_token") {
		t.Error(err)
	}
}

func TestTheCredentialNeedsAClientIDAndAUsernameForThePasswordGrant(t *testing.T) {
	app := OAuthApp{Instance: snowfake.Instance, ClientSecret: snowfake.ClientSecret, RedirectURI: snowfake.Redirect}
	if _, err := NewOAuth(app, OAuthOptions{Key: key}); err == nil || !strings.Contains(err.Error(), "client id") {
		t.Error(err)
	}
	app.ClientID = snowfake.ClientID
	if _, err := NewOAuth(app, OAuthOptions{Key: key, SignIn: "password"}); err == nil || !strings.Contains(err.Error(), "needs a username") {
		t.Error(err)
	}
	app.Instance = "http://dev12345.service-now.com"
	if _, err := NewOAuth(app, OAuthOptions{Key: key}); err == nil {
		t.Error("plain http was taken")
	}
}

// Signing in through the ServiceNow SDK's application, and public clients.

// person signs in for a profile: what they were shown, asked and answer with.
type person struct {
	shown, asked, opened []string
	answer               func(link string) (string, error)
}

func (p *person) ask(question string, hide bool) (string, error) {
	p.asked = append(p.asked, fmt.Sprintf("%s %v", question, hide))
	return p.answer(authorizeLink.FindString(p.shown[len(p.shown)-1]))
}

// signingIn is the credential for profile, whose person answers with answer.
func signingIn(t *testing.T, instance *snowfake.Fake, of Profile, answer func(string) (string, error), opts CredentialOptions) (*OAuth, *person, *httpfake.Transport) {
	t.Helper()
	client, transport := httpfake.Client(instance.Handler)
	signer := &person{answer: answer}
	opts.HTTPClient, opts.Ask = client, signer.ask
	opts.Notify = func(text string) { signer.shown = append(signer.shown, text) }
	opts.OpenBrowser = func(link string) error { signer.opened = append(signer.opened, link); return nil }
	if opts.HasBrowser == nil {
		opts.HasBrowser = func() bool { return false }
	}
	if opts.Getenv == nil {
		opts.Getenv = environment(nil)
	}
	if opts.Store == nil {
		opts.Store = tokenstore.NewMemory()
	}
	made, err := CredentialFor(of, opts)
	if err != nil {
		t.Fatal(err)
	}
	return made.(*OAuth), signer, transport
}

func approve(instance *snowfake.Fake) func(string) (string, error) {
	return func(link string) (string, error) { return instance.Approve(link, false) }
}

func always(text string) func(string) (string, error) {
	return func(string) (string, error) { return text, nil }
}

func lastForm(t *testing.T, transport *httpfake.Transport) url.Values {
	t.Helper()
	seen := transport.Seen()
	form, err := url.ParseQuery(seen[len(seen)-1].Body)
	if err != nil {
		t.Fatal(err)
	}
	return form
}

var (
	sdkProfile    = profile(func(p *Profile) { p.SignIn = "sdk" })
	publicProfile = profile(func(p *Profile) { p.ClientID, p.PublicClient = snowfake.PublicClientID, true })
)

func TestTheSDKSignInUsesTheInstancesOwnApplicationAndTheShownCode(t *testing.T) {
	if SDKClientID != snowfake.SDKClientID {
		t.Fatal("the fake's application is not the SDK's")
	}
	instance := snowfake.New()
	store := tokenstore.NewMemory()
	// A client id and secret in the environment are for another profile: never sent.
	env := environment(map[string]string{"SNOW_CLIENT_ID": "stale", "SNOW_CLIENT_SECRET": "stale"})
	oauth, signer, transport := signingIn(t, instance, sdkProfile, instance.ShownCode, CredentialOptions{Getenv: env, Store: store})
	token, err := oauth.GetToken(ctx, "", "")
	if err != nil || !instance.Issued(token.Token) {
		t.Fatal(err)
	}
	links := instance.Authorised()
	link := links[len(links)-1]
	if scope, sent := link["scope"]; link.Get("client_id") != SDKClientID || link.Get("redirect_uri") != SDKRedirectURI || !sent || scope[0] != "" {
		t.Error(link)
	}
	exchange := lastForm(t, transport)
	if _, secret := exchange["client_secret"]; secret || exchange.Get("client_id") != SDKClientID || exchange.Get("redirect_uri") != SDKRedirectURI {
		t.Error(exchange)
	}
	if strings.Join(signer.asked, "|") != "The code the page shows true" || !strings.Contains(signer.shown[0], SDKRole) {
		t.Error(signer.asked, signer.shown)
	}
	name := "servicenow|dev12345.service-now.com|" + SDKClientID + "|dev"
	if kept, found, _ := store.Load(name); !found || strings.Contains(kept, "client_secret") {
		t.Error(kept)
	}
	// The kept sign-in refreshes without a secret, and without asking.
	again, signer, transport := signingIn(t, instance, sdkProfile, instance.ShownCode, CredentialOptions{Store: store})
	if token, err := again.GetToken(ctx, "", ""); err != nil || !instance.Issued(token.Token) {
		t.Fatal(err)
	}
	refresh := lastForm(t, transport)
	if _, secret := refresh["client_secret"]; secret || refresh.Get("grant_type") != "refresh_token" || len(signer.asked) != 0 {
		t.Error(refresh, signer.asked)
	}
}

func TestTheSDKSignInAlsoTakesThePagesWholeAddress(t *testing.T) {
	instance := snowfake.New()
	oauth, _, _ := signingIn(t, instance, sdkProfile, approve(instance), CredentialOptions{})
	if token, err := oauth.GetToken(ctx, "", ""); err != nil || !instance.Issued(token.Token) {
		t.Fatal(err)
	}
}

func TestABadPasteIntoTheSDKSignInFails(t *testing.T) {
	for name, test := range map[string]struct{ answer, message string }{
		"garbage":      {"not a code at all", "not the code from the sign-in page"},
		"too long":     {strings.Repeat("a", 2049), "not the code from the sign-in page"},
		"nothing":      {"", "not the code from the sign-in page"},
		"forged":       {SDKRedirectURI + "?code=abcdefgh&state=forged", "state does not match"},
		"refused":      {SDKRedirectURI + "?error=access_denied", "sign-in failed: access_denied"},
		"unknown code": {"abcdefgh1234", "invalid_grant"},
	} {
		t.Run(name, func(t *testing.T) {
			oauth, _, _ := signingIn(t, snowfake.New(), sdkProfile, always(test.answer), CredentialOptions{})
			if _, err := oauth.GetToken(ctx, "", ""); !errs.Is(err, errs.Auth) || !strings.Contains(err.Error(), test.message) {
				t.Error(err)
			}
		})
	}
}

func TestABadPasteSaysWhichRoleThePageNeedsAndNotWhatWasPasted(t *testing.T) {
	oauth, _, _ := signingIn(t, snowfake.New(), sdkProfile, always("no code"), CredentialOptions{})
	_, err := oauth.GetToken(ctx, "", "")
	if err == nil || !strings.Contains(errs.As(err).Hint, SDKRole) || strings.Contains(err.Error(), "no code") {
		t.Error(err)
	}
}

func TestAnInstanceWithoutTheSDKApplicationIsExplained(t *testing.T) {
	instance := snowfake.New()
	instance.NoSDK = true
	oauth, _, _ := signingIn(t, instance, sdkProfile, instance.ShownCode, CredentialOptions{})
	if _, err := oauth.GetToken(ctx, "", ""); err == nil || !strings.Contains(errs.As(err).Hint, "no active ServiceNow SDK application") {
		t.Error(err)
	}
}

func TestAPublicClientSignsInWithoutASecret(t *testing.T) {
	instance := snowfake.New()
	store := tokenstore.NewMemory()
	env := environment(map[string]string{"SNOW_CLIENT_SECRET": "for-another-profile"})
	oauth, signer, transport := signingIn(t, instance, publicProfile, approve(instance), CredentialOptions{Getenv: env, Store: store})
	if token, err := oauth.GetToken(ctx, "", ""); err != nil || !instance.Issued(token.Token) {
		t.Fatal(err)
	}
	if _, secret := lastForm(t, transport)["client_secret"]; secret || oauth.App.ClientSecret != "" {
		t.Error("a public client sent a secret")
	}
	if strings.Join(signer.asked, "|") != "The address you landed on false" {
		t.Error(signer.asked)
	}
	if _, sent := instance.Authorised()[0]["scope"]; sent {
		t.Error("a scope nobody asked for was sent")
	}
	if kept, found, _ := store.Load(oauth.opts.Key); !found || strings.Contains(kept, "client_secret") {
		t.Error(kept)
	}
}

func TestAPublicClientTheInstanceDoesNotKnowIsExplained(t *testing.T) {
	instance := snowfake.New()
	// ClientID is a confidential entry, so without its secret the instance refuses it.
	confidential := profile(func(p *Profile) { p.ClientID, p.PublicClient = snowfake.ClientID, true })
	oauth, _, _ := signingIn(t, instance, confidential, approve(instance), CredentialOptions{})
	if _, err := oauth.GetToken(ctx, "", ""); err == nil || !strings.Contains(errs.As(err).Hint, "is a public client") {
		t.Error(err)
	}
}

func TestTheLinkOpensInABrowserWhenThereIsOne(t *testing.T) {
	instance := snowfake.New()
	for name, test := range map[string]struct {
		profile Profile
		answer  func(string) (string, error)
	}{
		"sdk":     {sdkProfile, instance.ShownCode},
		"browser": {publicProfile, approve(instance)},
	} {
		t.Run(name, func(t *testing.T) {
			oauth, signer, _ := signingIn(t, instance, test.profile, test.answer, CredentialOptions{HasBrowser: func() bool { return true }})
			if token, err := oauth.GetToken(ctx, "", ""); err != nil || !instance.Issued(token.Token) {
				t.Fatal(err)
			}
			if len(signer.opened) != 1 || !strings.Contains(signer.opened[0], "/oauth_auth.do?") {
				t.Error(signer.opened)
			}
		})
	}
}
