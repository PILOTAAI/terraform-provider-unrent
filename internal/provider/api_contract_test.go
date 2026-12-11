package provider

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// P22 A8 (docs/terraform-v2.md): the provider decodes the API's answers into its own structs. A field the API does not
// have reads as zero forever (a silent drift: the plan never sees the real value), so every JSON field of these
// structs must exist in the API's OpenAPI component schema it decodes (apps/control/openapi/v1.json, generated from
// the Worker's route table). Nested objects are checked where the schema describes them.
var apiContracts = map[string]any{
	"Service":            serviceAPI{},
	"Deployment":         deployment{},
	"Cron":               cronAPI{},
	"Database":           databaseAPI{},
	"DatabaseConnection": connectionAPI{}, // P22 B: the ephemeral unrent_database_connection
	"Domain":             domainAPI{},
	"Environment":        environmentAPI{},
	"Protection":         protectionAPI{},
	"DeployRule":         ruleAPI{},
	"BranchEnvRule":      branchRuleAPI{},
	"Channel":            channelAPI{},
	"StatusPage":         statusPageAPI{},
	"StatusComponent":    statusComponentAPI{},
	"Project":            projectAPI{},
	"StorageTarget":      storageTargetAPI{},
	"EnvVars":            envVarsAPI{},
	"Sandbox":            sandboxAPI{},
	"SandboxServer":      sandboxServerAPI{},
	"SandboxSettings":    sandboxSettingsAPI{},

	// P22 B: unrent_database's settings (database_settings.go)
	"DatabaseUpdate":         databaseUpdateAPI{},
	"DatabaseBackupReplicas": backupReplicasAPI{},
	"DatabaseRetention":      retentionAPI{},
	"DrillSchedule":          drillScheduleAPI{},
	"DatabaseExternal":       externalAPI{},
	"HaCluster":              haClusterAPI{}, // P22 B
	"Volume":                 volumeAPI{},    // P22 B
	"PreviewLimits":          previewLimitsAPI{},
	"PreviewSettings":        previewSettingsAPI{},
	"TemplateStack":          templateStackAPI{},
	"DomainRules":            domainRulesAPI{},  // P22 B
	"ServiceBuild":           serviceBuildAPI{}, // P22 B
	"ServiceSpec":            serviceSpecAPI{},
	"ServiceScale":           serviceScaleAPI{},
	"ScaleRule":              scaleRuleAPI{},
	"ServiceBuilder":         serviceBuilderAPI{},
	"Registries":             registriesAPI{},
	"RegistryCredential":     registryCredentialAPI{},
	"SourceConnections":      sourceConnectionsAPI{},

	// P22 C: status
	"StatusMaintenance":         statusMaintenanceAPI{},
	"StatusDomain":              statusDomainAPI{},
	"ScanGate":                  scanGateAPI{},
	"AutopilotSettings":         autopilotSettingsAPI{},
	"AutopilotRebootWindowSign": autopilotSignAPI{},
	"LogDrain":                  logDrainAPI{},
	"LogDrains":                 logDrainsAPI{},
	"LogServer":                 logServerAPI{},
	"LogRetention":              logRetentionAPI{},
	"AlertWebhook":              alertWebhookAPI{},
	"AlertMute":                 alertMuteAPI{},
	"SecretSource":              secretSourceAPI{},
	"SecretSources":             secretSourcesAPI{},
	"AiSettings":                aiSettingsAPI{},
	"AiProvider":                aiProviderAPI{},
	"BackupEncryption":          backupEncryptionAPI{},
	"OffsiteTarget":             offsiteTargetAPI{},
	// P22 D: ci-policy
	"CiLink":                ciLinkAPI{},
	"TwoPersonPolicy":       twoPersonPolicyAPI{},
	"ByokKey":               byokKeyAPI{},
	"ByokState":             byokStateAPI{},
	"ComplianceSettings":    complianceSettingsBody{},
	"ComplianceControl":     complianceControlBody{},
	"ComplianceException":   complianceExceptionBody{},
	"ComplianceChangeGate":  complianceChangeGateBody{},
	"ComplianceCodeGate":    complianceCodeGateBody{},
	"ComplianceResidency":   complianceResidencyBody{},
	"DnsConnection":         dnsConnectionAPI{},
	"DnsConnectionPending":  dnsConnectionPendingAPI{},
	"AcmeDelegation":        acmeDelegationAPI{},
	"Member":                memberAPI{},
	"MemberRequest":         memberRequestAPI{},
	"Invitation":            invitationAPI{},
	"SsoState":              ssoStateAPI{},
	"ScimState":             scimStateAPI{},
	"SsoConnection":         ssoConnectionAPI{},
	"NetworkServer":         networkServerAPI{},
	"NetworkMesh":           meshAPI{},
	"NetworkEnvironmentKey": meshKeyAPI{},
	"ServerSettings":        serverSettingsAPI{},
	"EnrollmentToken":       enrollmentTokenAPI{},
	// P22 gaps: enrollment-token
	"EnrollmentTokenStatus": enrollmentTokenStatusAPI{},
	"CloudConnection":       cloudConnectionAPI{},
	"CloudServer":           cloudServerAPI{},
	"CloudOptions":          cloudOptionsAPI{},
	"CloudServerDeletion":   cloudServerDeleteOut{}.CloudServerDeletion,

	// P22 gaps: server-update-policy
	"ServerUpdatePolicy": serverUpdatePolicyAPI{},
	// P22 gaps: ci-manage
	"CiManageRequest": memberRequestAPI{},
}

type jsonSchema struct {
	Ref        string                 `json:"$ref"`
	Type       any                    `json:"type"`
	Properties map[string]*jsonSchema `json:"properties"`
	Items      *jsonSchema            `json:"items"`
	OneOf      []*jsonSchema          `json:"oneOf"`
}

func TestProviderReadsOnlyFieldsTheAPIHas(t *testing.T) {
	b, err := os.ReadFile("../../../apps/control/openapi/v1.json")
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("not in the Unrent monorepo (the published provider repository has no OpenAPI document)")
	}
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Components struct {
			Schemas map[string]*jsonSchema `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	resolve := func(s *jsonSchema) *jsonSchema {
		for s != nil {
			switch {
			case s.Ref != "":
				s = doc.Components.Schemas[strings.TrimPrefix(s.Ref, "#/components/schemas/")]
			case len(s.OneOf) > 0: // { oneOf: [ $ref, null ] }
				var next *jsonSchema
				for _, o := range s.OneOf {
					if o.Ref != "" || o.Properties != nil {
						next = o
					}
				}
				if next == nil {
					return s
				}
				s = next
			default:
				return s
			}
		}
		return nil
	}
	var missing []string
	var check func(where string, typ reflect.Type, s *jsonSchema)
	check = func(where string, typ reflect.Type, s *jsonSchema) {
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice {
			typ = typ.Elem()
			if s = resolve(s); s != nil && s.Items != nil {
				s = s.Items
			}
		}
		s = resolve(s)
		if typ.Kind() != reflect.Struct || s == nil || s.Properties == nil {
			return // a scalar, or an object the schema leaves open
		}
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "" || name == "-" {
				continue
			}
			p, ok := s.Properties[name]
			if !ok {
				missing = append(missing, where+"."+name)
				continue
			}
			check(where+"."+name, f.Type, p)
		}
	}
	for component, v := range apiContracts {
		s, ok := doc.Components.Schemas[component]
		if !ok {
			t.Errorf("the API has no component %s", component)
			continue
		}
		check(component, reflect.TypeOf(v), s)
	}
	sort.Strings(missing)
	for _, m := range missing {
		t.Errorf("the provider reads %s, which the API's schema does not have", m)
	}
}
