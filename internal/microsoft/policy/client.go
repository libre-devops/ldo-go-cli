package policy

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/httpx"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
)

// Reading Azure Policy aliases from Resource Manager's providers API.
//
// GET /providers/{namespace}?$expand=resourceTypes/aliases gives every resource type of a
// provider with its capabilities and aliases. It is read at the tenant, so it needs no
// subscription, and any signed-in account may read it.

// ProvidersAPI is the API version the providers API is read at.
const ProvidersAPI = "2021-04-01"

var (
	providerNamespace = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*(?:\.[A-Za-z][A-Za-z0-9]*)+$`)
	typeWithin        = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*(?:/[A-Za-z][A-Za-z0-9]*)*$`)
)

// SplitType is a resource type (Microsoft.Network/virtualNetworks/subnets) or a namespace
// alone (Microsoft.Network) as its namespace and the type within it (empty for all of
// them), or an Input error for anything else.
func SplitType(name string) (string, string, error) {
	namespace, rest, _ := strings.Cut(name, "/")
	if !providerNamespace.MatchString(namespace) || rest != "" && !typeWithin.MatchString(rest) {
		return "", "", errs.Inputf("%s is not a resource type or a provider namespace", util.PythonRepr(name)).
			WithHint("give one such as Microsoft.Storage/storageAccounts, or Microsoft.Storage for all its types")
	}
	return namespace, rest, nil
}

// Client reads Azure Policy's aliases from Resource Manager.
type Client struct {
	API *httpx.Client
}

// New is a policy client for api's tenant, in its cloud.
func New(api microsoft.API) (*Client, error) {
	client, err := api.ARM("")
	if err != nil {
		return nil, err
	}
	return &Client{API: client}, nil
}

// Provider is the provider namespace with its resource types and their aliases.
func (c *Client) Provider(ctx context.Context, namespace string) (httpx.Object, error) {
	found, _, err := SplitType(namespace)
	if err != nil {
		return nil, err
	}
	params := url.Values{"api-version": {ProvidersAPI}, "$expand": {"resourceTypes/aliases"}}
	provider, err := c.API.Get(ctx, "/providers/"+found, params)
	if failed := errs.As(err); failed != nil && failed.Kind == errs.API && failed.Status == 404 {
		return nil, errs.NotFoundf("no resource provider %s", found).
			WithHint("check the namespace's spelling, such as Microsoft.Network")
	}
	return provider, err
}

// Aliases is the resource types names gives (each a type, or a namespace for all its
// types), with their aliases: one request for each namespace, spelt as first given. A type
// its provider lacks is a NotFound error.
func (c *Client) Aliases(ctx context.Context, names []string) (*Catalogue, error) {
	wanted := map[string][]string{}
	spelt := map[string]string{}
	order := []string{}
	for _, name := range names {
		namespace, rest, err := SplitType(name)
		if err != nil {
			return nil, err
		}
		key := strings.ToLower(namespace)
		if _, seen := spelt[key]; !seen {
			spelt[key] = namespace
			order = append(order, key)
		}
		item := ""
		if rest != "" {
			item = namespace + "/" + rest
		}
		wanted[key] = append(wanted[key], item)
	}
	catalogue := NewCatalogue("")
	for _, key := range order {
		provider, err := c.Provider(ctx, spelt[key])
		if err != nil {
			return nil, err
		}
		chosen := []string{}
		for _, item := range wanted[key] {
			if item != "" {
				chosen = append(chosen, item)
			}
		}
		filter := chosen
		if len(chosen) < len(wanted[key]) {
			filter = nil
		}
		found := FromProvider(provider, filter)
		if err := checkFound(chosen, found); err != nil {
			return nil, err
		}
		for _, item := range found {
			catalogue.Add(item)
		}
	}
	return catalogue, nil
}

func checkFound(chosen []string, found []*ResourceType) error {
	names := map[string]bool{}
	for _, item := range found {
		names[strings.ToLower(item.Name)] = true
	}
	missing := []string{}
	for _, name := range chosen {
		if !names[strings.ToLower(name)] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return errs.NotFoundf("no resource type %s", strings.Join(missing, ", ")).
			WithHint("the types of a provider are listed by giving its namespace alone")
	}
	return nil
}
