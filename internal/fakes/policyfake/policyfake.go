// Package policyfake is Azure Policy fakes: the providers API's answer for a provider, with
// its resource types' aliases.
package policyfake

import "github.com/libre-devops/ldo-go-cli/internal/fakes/armfake"

// Names the fakes use.
const (
	Storage  = "Microsoft.Storage/storageAccounts"
	TLS      = Storage + "/minimumTlsVersion"
	IPValues = Storage + "/networkAcls.ipRules[*].value"
)

// StorageProvider is the providers API's answer for Microsoft.Storage, cut down: one alias
// with no defaultPath, so its newest API version's path is read, and one with no name, left
// out.
func StorageProvider() map[string]any {
	return map[string]any{
		"id":        "/subscriptions/" + armfake.Subscription + "/providers/Microsoft.Storage",
		"namespace": "Microsoft.Storage",
		"resourceTypes": []any{
			map[string]any{
				"resourceType": "storageAccounts",
				"capabilities": "CrossResourceGroupResourceMove, SupportsTags, SupportsLocation",
				"aliases": []any{
					map[string]any{"name": TLS, "defaultPath": "properties.minimumTlsVersion",
						"defaultMetadata": map[string]any{"type": "String", "attributes": "Modifiable"}, "paths": []any{}},
					map[string]any{"name": IPValues, "defaultPath": "properties.networkAcls.ipRules[*].value",
						"defaultMetadata": map[string]any{"type": "String", "attributes": "None"}},
					map[string]any{"name": Storage + "/sku.name", "paths": []any{
						map[string]any{"apiVersions": []any{"2019-06-01"}, "path": "sku.oldName"},
						map[string]any{"apiVersions": []any{"2023-05-01", "2022-09-01"}, "path": "sku.name"},
					}},
					map[string]any{"name": "", "defaultPath": "properties.nothing"},
				},
			},
			map[string]any{"resourceType": "storageAccounts/blobServices", "capabilities": "None", "aliases": []any{}},
		},
	}
}
