package identity

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/AzureAD/microsoft-authentication-library-for-go/apps/cache"
	"github.com/AzureAD/microsoft-authentication-library-for-go/apps/public"

	"github.com/libre-devops/ldo-go-cli/internal/core/auth"
	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/tokenstore"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
)

// noConsent is Entra's code for an app that nobody has allowed to use the API asked for.
const noConsent = "AADSTS65001"

// Delegated signs a person in as themselves, with MSAL: a device code to enter
// (device-code) or a browser window (interactive). Their sign-in is kept in the store the
// profile's token_cache names, so the next command gets its tokens silently, from the
// refresh token, until it lapses.
type Delegated struct {
	client   public.Client
	kept     *storeCache
	flow     string
	clientID string
	notify   func(string)
	// mu serialises sign-ins, so one command never asks twice at once.
	mu sync.Mutex
}

func newDelegated(profile microsoft.Profile, opts Options) (*Delegated, error) {
	store := opts.Store
	if store == nil {
		opened, err := tokenstore.Open(profile.TokenCache, opts.Keychain)
		if err != nil {
			return nil, err
		}
		store = opened
	}
	clientID := profile.ClientID
	if clientID == "" {
		clientID = AzureCLIClientID
	}
	notify := opts.Notify
	if notify == nil {
		notify = func(string) {}
	}
	kept := &storeCache{store: store, key: "msal:" + clientID, notify: notify}
	options := []public.Option{
		public.WithAuthority(profile.Cloud.LoginURL + "/organizations"),
		public.WithCache(kept),
	}
	if opts.HTTPClient != nil {
		options = append(options, public.WithHTTPClient(opts.HTTPClient))
	}
	client, err := public.New(clientID, options...)
	if err != nil {
		return nil, errs.Authf("cannot set up the sign-in: %v", err)
	}
	return &Delegated{client: client, kept: kept, flow: profile.Auth, clientID: clientID, notify: notify}, nil
}

// GetToken is a token for resource in tenantID: silently from a kept sign-in when there
// is one, else by signing the person in.
func (d *Delegated) GetToken(ctx context.Context, resource, tenantID string) (auth.AccessToken, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	scopes := []string{Scope(resource)}
	result, err := d.silent(ctx, scopes, tenantID)
	if err == nil {
		return token(result, resource, tenantID), nil
	}
	if ctx.Err() != nil {
		return auth.AccessToken{}, ctx.Err() // the person stopped the run: ask them nothing more
	}
	if strings.Contains(err.Error(), noConsent) {
		// The sign-in is good, and another would be refused the same way.
		return auth.AccessToken{}, d.explain(err, resource, tenantID)
	}
	if result, err = d.signIn(ctx, scopes, tenantID); err != nil {
		return auth.AccessToken{}, d.explain(err, resource, tenantID)
	}
	return token(result, resource, tenantID), nil
}

func (d *Delegated) silent(ctx context.Context, scopes []string, tenantID string) (public.AuthResult, error) {
	accounts, err := d.client.Accounts(ctx)
	if err != nil || len(accounts) == 0 {
		return public.AuthResult{}, fmt.Errorf("no kept sign-in")
	}
	// The account whose home is this tenant, else the first: a guest's refresh token from
	// its home tenant gets tokens for the others it is in.
	account := accounts[0]
	for _, candidate := range accounts {
		if strings.EqualFold(candidate.Realm, tenantID) {
			account = candidate
			break
		}
	}
	return d.client.AcquireTokenSilent(ctx, scopes, public.WithSilentAccount(account), public.WithTenantID(tenantID))
}

func (d *Delegated) signIn(ctx context.Context, scopes []string, tenantID string) (public.AuthResult, error) {
	if d.flow == "interactive" {
		d.notify("signing in to tenant " + tenantID + " in the browser...")
		return d.client.AcquireTokenInteractive(ctx, scopes, public.WithTenantID(tenantID),
			public.WithRedirectURI("http://localhost"))
	}
	code, err := d.client.AcquireTokenByDeviceCode(ctx, scopes, public.WithTenantID(tenantID))
	if err != nil {
		return public.AuthResult{}, err
	}
	d.notify(code.Result.Message)
	return code.AuthenticationResult(ctx)
}

func (d *Delegated) explain(err error, resource, tenantID string) error {
	message := entraSaid(err)
	if reason := LapseReason(message); reason != "" {
		return errs.Reauthf(tenantID, reason, "the sign-in to tenant %s was refused: %s", tenantID, reason)
	}
	if strings.Contains(message, noConsent) {
		return errs.Authf("the app %s has no permission for %s in this tenant", d.clientID, resource).
			WithHint("the sign-in itself is fine. Add a permission for that API to the app and have " +
				"an administrator consent to it, or use a profile that signs in with the Azure " +
				"CLI. To consent yourself, run '" + brand.Command + " entra sign-out' for this " +
				"profile, then the command again")
	}
	return errs.Authf("the %s sign-in failed: %s", d.flow, message)
}

// entraSaid is what Entra ID said in err, on one line. MSAL's own first line only names the
// call and its status; Entra's reason is in the reply, which is JSON, on the next.
func entraSaid(err error) string {
	text := err.Error()
	at := strings.Index(text, "AADSTS")
	if at < 0 {
		return firstLine(text)
	}
	said := text[at:]
	for _, end := range []string{"\"", "\n", `\r`, `\n`, " Trace ID:"} {
		said, _, _ = strings.Cut(said, end)
	}
	return strings.TrimSpace(said)
}

func token(result public.AuthResult, resource, tenantID string) auth.AccessToken {
	return auth.AccessToken{Token: result.AccessToken, ExpiresOn: result.ExpiresOn.UTC(),
		TenantID: strings.ToLower(tenantID), Resource: resource}
}

// SignedIn is the accounts a kept sign-in holds: their user names.
func (d *Delegated) SignedIn(ctx context.Context) ([]string, error) {
	accounts, err := d.accounts(ctx)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, account := range accounts {
		names = append(names, account.PreferredUsername)
	}
	return names, nil
}

// SignOut forgets every kept sign-in for this app, and is how many there were. The run it is
// called in still remembers them, until it ends.
func (d *Delegated) SignOut(ctx context.Context) (int, error) {
	accounts, err := d.accounts(ctx)
	if err != nil {
		return 0, err
	}
	_, err = d.kept.store.Delete(d.kept.key)
	return len(accounts), err
}

// accounts are the accounts a kept sign-in holds, or why there is no telling.
func (d *Delegated) accounts(ctx context.Context) ([]public.Account, error) {
	accounts, err := d.client.Accounts(ctx)
	if err == nil {
		err = d.kept.failed
	}
	return accounts, err
}

// storeCache is MSAL's cache, kept in a token store under one key: MSAL reads it before
// each call and writes it after, so a sign-in outlasts the command that made it.
//
// Its access tokens are never kept. Each command starts with a new one, which has what has
// changed since the last, such as a role activated in PIM.
//
// A store that cannot be used does not stop the command. The person is told why, once, and
// signs in for this command alone, which MSAL remembers by itself. What could not be read is
// never written over.
type storeCache struct {
	store  tokenstore.Store
	key    string
	notify func(string)
	// failed is why the store is no longer used, and damaged that what it has is not.
	failed  error
	damaged bool
}

func (s *storeCache) Replace(ctx context.Context, into cache.Unmarshaler, _ cache.ReplaceHints) error {
	if s.failed != nil || s.damaged {
		return nil
	}
	text, found, err := s.store.Load(s.key)
	if err != nil {
		return s.fail(ctx, "The kept sign-in cannot be used, so this one is for this command alone", err)
	}
	if !found {
		return nil
	}
	kept, err := withoutAccessTokens([]byte(text)) // an earlier version kept them
	if err != nil || into.Unmarshal(kept) != nil {
		s.damaged = true
		s.notify("The kept sign-in is damaged. The next one replaces it.")
	}
	return nil
}

func (s *storeCache) Export(ctx context.Context, from cache.Marshaler, _ cache.ExportHints) error {
	if s.failed != nil {
		return nil
	}
	text, err := from.Marshal()
	if err == nil {
		text, err = withoutAccessTokens(text)
	}
	if err != nil {
		return err
	}
	if err := s.store.Save(s.key, string(text)); err != nil {
		return s.fail(ctx, "The sign-in could not be kept for the next command", err)
	}
	return nil
}

// withoutAccessTokens is what MSAL has to remember between commands.
func withoutAccessTokens(contract []byte) ([]byte, error) {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(contract, &parts); err != nil {
		return nil, err
	}
	delete(parts, "AccessToken")
	return json.Marshal(parts)
}

// fail stops using the store, and says what that means and why. It is an error only when the
// person stopped the run, which is not the store's failure.
func (s *storeCache) fail(ctx context.Context, what string, why error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.failed = why
	said := what + ": " + why.Error() + "."
	if hint := errs.HintOf(why); hint != "" {
		said += " To fix it: " + hint + "."
	}
	s.notify(said)
	return nil
}
