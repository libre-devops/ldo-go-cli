// Package copilot is Copilot agents: Microsoft 365 Copilot app packages and Security Copilot
// manifests.
//
// It checks them offline against Microsoft's own schemas and documented rules (Validate),
// runs their KQL in the Kusto emulator (FindQueries, LoadQueryTests), and lists and
// publishes app packages in an organisation's catalog through Graph (Client). It is a
// composite of core, the shared Microsoft layer and the detections feature, whose Kusto
// emulator and table schemas the KQL tests use.
//
//	findings, err := copilot.Validate([]string{"appPackage.zip"}, false)
//	if copilot.Failed(findings) { ... }
package copilot
