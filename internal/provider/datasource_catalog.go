package provider

// P22 A6 (docs/terraform-v2.md): templates as data. A project's environment templates (definition-only snapshots,
// src/envmodel/do.ts templateView), the template catalog (src/templates/catalog.ts summary) and one catalog template
// with its variables (the catalog's Template, as getTemplate answers it after noSecrets).

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// ---------------------------------------------------------------- unrent_environment_templates

type environmentTemplatesDataSource struct{ dsBase }

func newEnvironmentTemplatesDataSource() datasource.DataSource {
	return &environmentTemplatesDataSource{}
}

type environmentTemplateDSModel struct {
	ID              types.String   `tfsdk:"id"`
	Name            types.String   `tfsdk:"name"`
	FromEnvironment types.String   `tfsdk:"from_environment"`
	CreatedBy       types.String   `tfsdk:"created_by"`
	CreatedAt       types.String   `tfsdk:"created_at"`
	Services        []types.String `tfsdk:"services"`
	Databases       []types.String `tfsdk:"databases"`
	SecretNames     []types.String `tfsdk:"secret_names"`
}

type environmentTemplatesDSModel struct {
	ProjectID types.String                 `tfsdk:"project_id"`
	Templates []environmentTemplateDSModel `tfsdk:"templates"`
}

func (d *environmentTemplatesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_environment_templates"
}

func (d *environmentTemplatesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A project's environment templates (oldest first): definition-only snapshots of an environment that new environments and sandboxes are made from. Save one with `unrent_environment_template`.",
		Attributes: map[string]schema.Attribute{
			"project_id": schema.StringAttribute{Required: true, Validators: []validator.String{projectValidator()}},
			"templates": schema.ListNestedAttribute{Computed: true, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"id":               schema.StringAttribute{Computed: true, MarkdownDescription: "`etp_…`"},
				"name":             computedStr,
				"from_environment": schema.StringAttribute{Computed: true, MarkdownDescription: "The environment it was saved from; null when that is not recorded."},
				"created_by":       schema.StringAttribute{Computed: true, MarkdownDescription: "Who saved it (`usr_…`)."},
				"created_at":       schema.StringAttribute{Computed: true, MarkdownDescription: "RFC 3339."},
				"services":         schema.ListAttribute{Computed: true, ElementType: types.StringType},
				"databases":        schema.ListAttribute{Computed: true, ElementType: types.StringType},
				"secret_names":     schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Names of the secrets an environment made from it needs (never a value)."},
			}}},
		},
	}
}

func (d *environmentTemplatesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m environmentTemplatesDSModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Templates []struct {
			ID          string   `json:"id"`
			Name        string   `json:"name"`
			FromEnv     *string  `json:"from_env"`
			CreatedBy   string   `json:"created_by"`
			CreatedAt   int64    `json:"created_at"`
			Services    []string `json:"services"`
			Databases   []string `json:"databases"`
			SecretNames []string `json:"secret_names"`
		} `json:"templates"`
	}
	project := m.ProjectID.ValueString()
	if err := d.c.Get(ctx, client.OpListEnvironmentTemplates, client.Params{"project": project}, nil, &out); err != nil {
		failNotFound(&resp.Diagnostics, "Listing environment templates failed", "No project "+project, err)
		return
	}
	m.Templates = []environmentTemplateDSModel{}
	for _, t := range out.Templates {
		m.Templates = append(m.Templates, environmentTemplateDSModel{
			ID: types.StringValue(t.ID), Name: types.StringValue(t.Name), FromEnvironment: nullStr(t.FromEnv), CreatedBy: types.StringValue(t.CreatedBy), CreatedAt: msTime(t.CreatedAt),
			Services: apiStrings(t.Services), Databases: apiStrings(t.Databases), SecretNames: apiStrings(t.SecretNames),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// ---------------------------------------------------------------- unrent_templates

type templatesDataSource struct{ dsBase }

func newTemplatesDataSource() datasource.DataSource { return &templatesDataSource{} }

type catalogDatabaseDSModel struct {
	ID      types.String `tfsdk:"id"`
	Engine  types.String `tfsdk:"engine"`
	Version types.String `tfsdk:"version"`
}

type catalogTemplateDSModel struct {
	ID          types.String             `tfsdk:"id"`
	Version     types.Int64              `tfsdk:"version"`
	Name        types.String             `tfsdk:"name"`
	Category    types.String             `tfsdk:"category"`
	Description types.String             `tfsdk:"description"`
	Status      types.String             `tfsdk:"status"`
	Website     types.String             `tfsdk:"website"`
	Tags        []types.String           `tfsdk:"tags"`
	MemoryMB    types.Int64              `tfsdk:"memory_mb"`
	DiskMB      types.Int64              `tfsdk:"disk_mb"`
	Databases   []catalogDatabaseDSModel `tfsdk:"databases"`
}

type catalogCategoryDSModel struct {
	ID    types.String `tfsdk:"id"`
	Label types.String `tfsdk:"label"`
	Count types.Int64  `tfsdk:"count"`
}

type templatesDSModel struct {
	Query      types.String             `tfsdk:"query"`
	Category   types.String             `tfsdk:"category"`
	Digest     types.String             `tfsdk:"digest"`
	Templates  []catalogTemplateDSModel `tfsdk:"templates"`
	Categories []catalogCategoryDSModel `tfsdk:"categories"`
}

// catalogDatabaseAPI is a template's database as the catalog and its summary give it.
type catalogDatabaseAPI struct {
	ID      string `json:"id"`
	Engine  string `json:"engine"`
	Version string `json:"version"`
}

type catalogResourcesAPI struct {
	MemoryMB int64  `json:"memory_mb"`
	DiskMB   *int64 `json:"disk_mb"`
}

func catalogDatabases(in []catalogDatabaseAPI) []catalogDatabaseDSModel {
	out := []catalogDatabaseDSModel{}
	for _, d := range in {
		out = append(out, catalogDatabaseDSModel{ID: types.StringValue(d.ID), Engine: types.StringValue(d.Engine), Version: types.StringValue(d.Version)})
	}
	return out
}

func catalogDatabaseAttr() schema.Attribute {
	return schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The managed databases it creates.", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
		"id": computedStr, "engine": computedStr, "version": computedStr,
	}}}
}

func (d *templatesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_templates"
}

func (d *templatesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The template catalog: the published apps Unrent deploys as a stack (their services, databases and generated secrets), optionally found by words (`query`) or `category`. Read one with `unrent_template`.",
		Attributes: map[string]schema.Attribute{
			"query":    schema.StringAttribute{Optional: true, MarkdownDescription: "Words to find in the name, description, tags or category.", Validators: []validator.String{stringvalidator.LengthBetween(1, 200)}},
			"category": schema.StringAttribute{Optional: true, MarkdownDescription: "Only templates of this category (see `categories`).", Validators: []validator.String{categoryValidator()}},
			"digest":   schema.StringAttribute{Computed: true, MarkdownDescription: "The catalog's digest (changes with any template)."},
			"templates": schema.ListNestedAttribute{Computed: true, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"id": computedStr, "version": schema.Int64Attribute{Computed: true, MarkdownDescription: "The template's version (each pin bump is one)."},
				"name": computedStr, "category": computedStr, "description": computedStr,
				"status":    schema.StringAttribute{Computed: true, MarkdownDescription: "`published` (the catalog lists only those)."},
				"website":   computedStr,
				"tags":      schema.ListAttribute{Computed: true, ElementType: types.StringType},
				"memory_mb": schema.Int64Attribute{Computed: true, MarkdownDescription: "The memory the stack needs."},
				"disk_mb":   schema.Int64Attribute{Computed: true, MarkdownDescription: "The disk it needs; null when the template does not say."},
				"databases": catalogDatabaseAttr(),
			}}},
			"categories": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The categories with published templates (whatever the filters).", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"id": computedStr, "label": computedStr, "count": schema.Int64Attribute{Computed: true},
			}}},
		},
	}
}

func (d *templatesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m templatesDSModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Digest     string `json:"digest"`
		Categories []struct {
			ID    string `json:"id"`
			Label string `json:"label"`
			Count int64  `json:"count"`
		} `json:"categories"`
		Templates []struct {
			ID          string               `json:"id"`
			Version     int64                `json:"version"`
			Name        string               `json:"name"`
			Category    string               `json:"category"`
			Description string               `json:"description"`
			Status      string               `json:"status"`
			Website     string               `json:"website"`
			Tags        []string             `json:"tags"`
			Resources   catalogResourcesAPI  `json:"resources"`
			Databases   []catalogDatabaseAPI `json:"databases"`
		} `json:"templates"`
	}
	if err := d.c.Get(ctx, client.OpListTemplates, nil, envQuery("q", str(m.Query), "category", str(m.Category)), &out); err != nil {
		fail(&resp.Diagnostics, "Listing the template catalog failed", err)
		return
	}
	m.Digest = types.StringValue(out.Digest)
	m.Templates = []catalogTemplateDSModel{}
	for _, t := range out.Templates {
		m.Templates = append(m.Templates, catalogTemplateDSModel{
			ID: types.StringValue(t.ID), Version: types.Int64Value(t.Version), Name: types.StringValue(t.Name), Category: types.StringValue(t.Category),
			Description: types.StringValue(t.Description), Status: types.StringValue(t.Status), Website: types.StringValue(t.Website), Tags: apiStrings(t.Tags),
			MemoryMB: types.Int64Value(t.Resources.MemoryMB), DiskMB: nullInt(t.Resources.DiskMB), Databases: catalogDatabases(t.Databases),
		})
	}
	m.Categories = []catalogCategoryDSModel{}
	for _, c := range out.Categories {
		m.Categories = append(m.Categories, catalogCategoryDSModel{ID: types.StringValue(c.ID), Label: types.StringValue(c.Label), Count: types.Int64Value(c.Count)})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// ---------------------------------------------------------------- unrent_template

type templateDataSource struct{ dsBase }

func newTemplateDataSource() datasource.DataSource { return &templateDataSource{} }

type templateVariableDSModel struct {
	Name        types.String   `tfsdk:"name"`
	Label       types.String   `tfsdk:"label"`
	Description types.String   `tfsdk:"description"`
	Type        types.String   `tfsdk:"type"`
	Default     types.String   `tfsdk:"default"`
	Values      []types.String `tfsdk:"values"`
	Required    types.Bool     `tfsdk:"required"`
	Optional    types.Bool     `tfsdk:"optional"`
	Secret      types.Bool     `tfsdk:"secret"`
	Generated   types.Bool     `tfsdk:"generated"`
	Credential  types.Bool     `tfsdk:"credential"`
}

type templatePortDSModel struct {
	Service types.String `tfsdk:"service"`
	Port    types.Int64  `tfsdk:"port"`
	Public  types.Bool   `tfsdk:"public"`
}

type templateDSModel struct {
	ID          types.String              `tfsdk:"id"`
	Version     types.Int64               `tfsdk:"version"`
	Name        types.String              `tfsdk:"name"`
	Category    types.String              `tfsdk:"category"`
	Description types.String              `tfsdk:"description"`
	Status      types.String              `tfsdk:"status"`
	Website     types.String              `tfsdk:"website"`
	License     types.String              `tfsdk:"license"`
	Notes       types.String              `tfsdk:"notes"`
	SetupGate   types.Bool                `tfsdk:"setup_gate"`
	MemoryMB    types.Int64               `tfsdk:"memory_mb"`
	DiskMB      types.Int64               `tfsdk:"disk_mb"`
	Digest      types.String              `tfsdk:"digest"`
	Images      []types.String            `tfsdk:"images"`
	Databases   []catalogDatabaseDSModel  `tfsdk:"databases"`
	Ports       []templatePortDSModel     `tfsdk:"ports"`
	Variables   []templateVariableDSModel `tfsdk:"variables"`
	Definition  types.String              `tfsdk:"definition"`
}

func (d *templateDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_template"
}

func (d *templateDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	b := func(desc string) schema.Attribute {
		return schema.BoolAttribute{Computed: true, MarkdownDescription: desc}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "One published template of the catalog: what it is, what it needs, its variables (types, defaults, which secrets the server generates) and its whole definition as JSON (services, health checks, persistent paths, pinned images, Compose file). A quarantined or retired template is an error.",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Required: true, MarkdownDescription: "The template's id, e.g. `umami`.", Validators: []validator.String{catalogValidator()}},
			"version": schema.Int64Attribute{Computed: true},
			"name":    computedStr, "category": computedStr, "description": computedStr,
			"status":  schema.StringAttribute{Computed: true, MarkdownDescription: "`published`."},
			"website": computedStr, "license": computedStr,
			"notes":      schema.StringAttribute{Computed: true, MarkdownDescription: "What to do after the first deploy; null when none."},
			"setup_gate": b("Its routes sit behind an access password until the deployer opens them (a first-visitor setup wizard)."),
			"memory_mb":  schema.Int64Attribute{Computed: true},
			"disk_mb":    schema.Int64Attribute{Computed: true, MarkdownDescription: "null when the template does not say."},
			"digest":     schema.StringAttribute{Computed: true, MarkdownDescription: "The definition's digest (recorded with every deploy)."},
			"images":     schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The images it runs, pinned by digest."},
			"databases":  catalogDatabaseAttr(),
			"ports": schema.ListNestedAttribute{Computed: true, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"service": computedStr, "port": schema.Int64Attribute{Computed: true}, "public": schema.BoolAttribute{Computed: true},
			}}},
			"variables": schema.ListNestedAttribute{Computed: true, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"name": computedStr, "label": computedStr,
				"description": schema.StringAttribute{Computed: true, MarkdownDescription: "null when it has none."},
				"type":        schema.StringAttribute{Computed: true, MarkdownDescription: "`string`, `url`, `email`, `hostname`, `integer`, `boolean`, `enum` or `secret`."},
				"default":     schema.StringAttribute{Computed: true, MarkdownDescription: "null when it has none."},
				"values":      schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "An `enum`'s values; null otherwise."},
				"required":    b("A value must be given."),
				"optional":    b("It may be left empty."),
				"secret":      b("A secret: given sealed to the server, or generated."),
				"generated":   b("A secret Unrent generates when none is given."),
				"credential":  b("A sign-in secret, generated in the deployer's browser and shown to that person once."),
			}}},
			"definition": schema.StringAttribute{Computed: true, MarkdownDescription: "The whole template as the API answers it, as JSON (never a secret: the API drops secret-bearing keys)."},
		},
	}
}

func (d *templateDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m templateDSModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Template json.RawMessage `json:"template"`
	}
	id := m.ID.ValueString()
	if err := d.c.Get(ctx, client.OpGetTemplate, client.Params{"template": id}, nil, &out); err != nil {
		failNotFound(&resp.Diagnostics, "Reading the template failed", "No template "+id+" in the catalog", err)
		return
	}
	var t struct {
		ID          string               `json:"id"`
		Version     int64                `json:"version"`
		Name        string               `json:"name"`
		Category    string               `json:"category"`
		Description string               `json:"description"`
		Status      string               `json:"status"`
		Website     string               `json:"website"`
		License     string               `json:"license"`
		Notes       *string              `json:"notes"`
		SetupGate   bool                 `json:"setup_gate"`
		Resources   catalogResourcesAPI  `json:"resources"`
		Digest      string               `json:"digest"`
		Images      []string             `json:"images"`
		Databases   []catalogDatabaseAPI `json:"databases"`
		Ports       []struct {
			Service string `json:"service"`
			Port    int64  `json:"port"`
			Public  bool   `json:"public"`
		} `json:"ports"`
		Variables []struct {
			Name        string    `json:"name"`
			Label       string    `json:"label"`
			Description *string   `json:"description"`
			Type        string    `json:"type"`
			Default     *string   `json:"default"`
			Values      []string  `json:"values"`
			Required    bool      `json:"required"`
			Optional    bool      `json:"optional"`
			Generate    *struct{} `json:"generate"`
			Credential  bool      `json:"credential"`
		} `json:"variables"`
	}
	var def bytes.Buffer
	if err := json.Unmarshal(out.Template, &t); err != nil || json.Compact(&def, out.Template) != nil || t.ID == "" {
		resp.Diagnostics.AddError("Reading the template failed", "The API answered no template for "+id+".")
		return
	}
	m = templateDSModel{
		ID: types.StringValue(t.ID), Version: types.Int64Value(t.Version), Name: types.StringValue(t.Name), Category: types.StringValue(t.Category),
		Description: types.StringValue(t.Description), Status: types.StringValue(t.Status), Website: types.StringValue(t.Website), License: types.StringValue(t.License),
		Notes: nullStr(t.Notes), SetupGate: types.BoolValue(t.SetupGate), MemoryMB: types.Int64Value(t.Resources.MemoryMB), DiskMB: nullInt(t.Resources.DiskMB),
		Digest: types.StringValue(t.Digest), Images: apiStrings(t.Images), Databases: catalogDatabases(t.Databases),
		Ports: []templatePortDSModel{}, Variables: []templateVariableDSModel{}, Definition: types.StringValue(def.String()),
	}
	for _, p := range t.Ports {
		m.Ports = append(m.Ports, templatePortDSModel{Service: types.StringValue(p.Service), Port: types.Int64Value(p.Port), Public: types.BoolValue(p.Public)})
	}
	for _, v := range t.Variables {
		var values []types.String // null unless an enum lists them
		if v.Values != nil {
			values = apiStrings(v.Values)
		}
		m.Variables = append(m.Variables, templateVariableDSModel{
			Name: types.StringValue(v.Name), Label: types.StringValue(v.Label), Description: nullStr(v.Description), Type: types.StringValue(v.Type), Default: nullStr(v.Default),
			Values: values, Required: types.BoolValue(v.Required), Optional: types.BoolValue(v.Optional), Secret: types.BoolValue(v.Type == "secret"),
			Generated: types.BoolValue(v.Generate != nil), Credential: types.BoolValue(v.Credential),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
