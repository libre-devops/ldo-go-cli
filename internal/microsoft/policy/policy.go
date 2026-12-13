// Package policy evaluates Azure Policy definitions against resources offline, as Azure
// Policy would, and reads the aliases evaluating needs from Resource Manager's providers
// API.
//
// LoadDefinition reads a definition in any of its shapes, ResolveParameters gives its
// parameters' values, ReadCatalogue reads a file of aliases (Client.Aliases fetches them,
// WriteCatalogue saves them), and Evaluate says what the definition decides about one
// resource: the effect Azure applies, compliant, not_applicable or failed. LoadSuite and
// RunSuite test definitions against the cases in their test files. The providers API rests
// on Resource Manager access, so there are no token scope requirements to declare.
package policy
