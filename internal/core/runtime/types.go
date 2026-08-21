package runtime

import "github.com/onevent/cpa-usage-statistics/internal/core/contract"

const (
	pluginID          = contract.PluginID
	pluginName        = contract.PluginName
	pluginVersion     = contract.PluginVersion
	pluginDescription = contract.PluginDescription
	abiVersion        = contract.ABIVersion
	schemaVersion     = contract.SchemaVersion
)

// ABIVersion is the CPA plugin ABI version implemented by this package.
const ABIVersion uint32 = abiVersion

type envelope = contract.Envelope
type envelopeError = contract.EnvelopeError
type lifecycleRequest = contract.LifecycleRequest
type registration = contract.Registration
type pluginMetadata = contract.PluginMetadata
type configField = contract.ConfigField
type registrationCapabilities = contract.RegistrationCapabilities
type usageRecord = contract.UsageRecord
type usageFailure = contract.UsageFailure
type usageDetail = contract.UsageDetail
type managementRegistrationRequest = contract.ManagementRegistrationRequest
type managementRegistrationResponse = contract.ManagementRegistrationResponse
type managementRoute = contract.ManagementRoute
type resourceRoute = contract.ResourceRoute
type managementRequest = contract.ManagementRequest
type managementResponse = contract.ManagementResponse
