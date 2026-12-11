package provider

// docs/service-rules.md §9: unrent_service_rules — which services of one environment may talk to each other, as
// Environment → Who can talk to whom sets it. One resource per environment: mode (observe or enforce; no resource is
// off), intra_service, and a set of rule blocks. The API takes the whole policy and numbers it (the generation the
// agents never go back from); links come from link_database and are never sent. A change that only tightens is
// applied without approval (service_rules.tighten; each server's agent checks it is tighter); one that loosens
// anything waits for the approvers' passkeys (policy.service_rules.set): the provider prints the approval page and
// waits, as unrent_service_egress does, and never approves. Destroying it turns the rules off, a loosening.
//
// The configuration must be the canonical form (one rule per from, to, to_type and protocol; ports neither
// overlapping nor adjacent; a single port written as itself), checked at plan time, so the state the API answers is
// the configuration and no plan shows a perpetual diff. Concurrency: the generation refreshed is checked before a
// change and sent as if_generation, so a console change in between is reported (service_rules_generation_conflict),
// never overwritten; a change already waiting that is exactly this one is waited for again rather than asked twice.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// dbOrServiceRe is a rule's target: a service name (hyphens) or a database name (underscores).
var dbOrServiceRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)

type serviceRulesResource struct{ base }

func newServiceRulesResource() resource.Resource { return &serviceRulesResource{} }

type serviceRuleModel struct {
	From     types.String `tfsdk:"from"`
	To       types.String `tfsdk:"to"`
	ToType   types.String `tfsdk:"to_type"`
	Protocol types.String `tfsdk:"protocol"`
	Ports    types.Set    `tfsdk:"ports"`
}

type serviceRulesModel struct {
	ID           types.String `tfsdk:"id"`
	Environment  types.String `tfsdk:"environment"`
	Mode         types.String `tfsdk:"mode"`
	IntraService types.Bool   `tfsdk:"intra_service"`
	Rules        types.Set    `tfsdk:"rule"`
	Generation   types.Int64  `tfsdk:"generation"`
	Status       types.String `tfsdk:"status"`
	Unresolved   types.List   `tfsdk:"unresolved"`
	PendingJob   types.String `tfsdk:"pending_job_id"`
	ApproveURL   types.String `tfsdk:"approve_url"`
	// OverrideFile changes rules an unrent.toml manages anyway (docs/config-file.md §8).
	OverrideFile types.Bool `tfsdk:"override_file"`
}

var ruleAttrTypes = map[string]attr.Type{"from": types.StringType, "to": types.StringType, "to_type": types.StringType, "protocol": types.StringType, "ports": types.SetType{ElemType: types.StringType}}

// rulesRuleAPI is a rule as the API shows and takes it.
type rulesRuleAPI struct {
	From     string   `json:"from"`
	To       string   `json:"to"`
	ToType   string   `json:"to_type"`
	Protocol string   `json:"protocol"`
	Ports    []string `json:"ports"`
}

func (r rulesRuleAPI) key() string { return r.From + "|" + r.ToType + "|" + r.To + "|" + r.Protocol }

// rulesAPI is GET /environments/{env}/service-rules (the fields the provider reads).
type rulesAPI struct {
	Mode         string         `json:"mode"`
	IntraService bool           `json:"intra_service"`
	Rules        []rulesRuleAPI `json:"rules"`
	Generation   int64          `json:"generation"`
	Unresolved   []string       `json:"unresolved"`
	Servers      []struct {
		AgentID string `json:"agent_id"`
		Capable bool   `json:"capable"`
		State   string `json:"state"`
	} `json:"servers"`
	Pending *struct {
		State  string `json:"state"`
		Policy *struct {
			Mode         string         `json:"mode"`
			IntraService bool           `json:"intra_service"`
			Rules        []rulesRuleAPI `json:"rules"`
		} `json:"policy"`
		Jobs []struct {
			JobID string `json:"job_id"`
		} `json:"jobs"`
	} `json:"pending"`
}

type rulesWant struct {
	Mode         string
	IntraService bool
	Rules        []rulesRuleAPI
	// Override sends override_file (rules an unrent.toml manages change anyway); same() ignores it.
	Override bool
}

func sortRules(rs []rulesRuleAPI) []rulesRuleAPI {
	out := append([]rulesRuleAPI(nil), rs...)
	for i := range out {
		out[i].Ports = append([]string(nil), out[i].Ports...)
		sort.Slice(out[i].Ports, func(a, b int) bool { return portLo(out[i].Ports[a]) < portLo(out[i].Ports[b]) })
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key() < out[j].key() })
	return out
}

func portLo(s string) int {
	lo, _, _ := strings.Cut(s, "-")
	n, _ := strconv.Atoi(lo)
	return n
}

func (w rulesWant) same(mode string, intra bool, rules []rulesRuleAPI) bool {
	return w.Mode == mode && w.IntraService == intra && fmt.Sprint(sortRules(w.Rules)) == fmt.Sprint(sortRules(rules))
}

// rulePorts reads one rule's ports in canonical form: "N" or "N-M" (N < M), 1..65535, sorted ranges that neither
// overlap nor touch. It says how to write them otherwise.
func rulePorts(ports []string) error {
	type rg struct{ lo, hi int }
	var rs []rg
	for _, p := range ports {
		lo, hi, isRange := strings.Cut(p, "-")
		a, err1 := strconv.Atoi(lo)
		b := a
		var err2 error
		if isRange {
			b, err2 = strconv.Atoi(hi)
		}
		if err1 != nil || err2 != nil || strconv.Itoa(a) != lo || (isRange && strconv.Itoa(b) != hi) || a < 1 || b > 65535 {
			return fmt.Errorf("%q is not a port or a range low-high (1 to 65535, no leading zero)", p)
		}
		if isRange && b <= a {
			if b == a {
				return fmt.Errorf("write %q as %q", p, lo)
			}
			return fmt.Errorf("%q is reversed: write %d-%d", p, b, a)
		}
		rs = append(rs, rg{a, b})
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].lo < rs[j].lo })
	for i := 1; i < len(rs); i++ {
		if rs[i].lo <= rs[i-1].hi+1 {
			return fmt.Errorf("ports %d-%d and %d-%d overlap or touch: write them as one range", rs[i-1].lo, rs[i-1].hi, rs[i].lo, rs[i].hi)
		}
	}
	return nil
}

func (r *serviceRulesResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service_rules"
}

func (r *serviceRulesResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	computed := func(d string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: d}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Which services of one environment may talk to each other, on which ports (Environment → Who can talk to whom; docs/service-rules.md). Without this resource every container of the environment reaches every other. `observe` blocks nothing and lists in the console what `enforce` would block; `enforce` lets only the rules and the built-in paths (replies, the ingress to routed services, public ports, linked databases, a database's own containers, the mesh) through. A change that only narrows (a rule or port removed, observe to enforce) is applied at once, each server checking it is narrower; one that opens a path (a rule or port added, enforce to observe) is a policy job: the provider prints the approval page and waits for approvers' passkeys, and never approves. Destroying it turns the rules off, which needs the passkeys too. Rules may name services or databases that do not run yet: they are inert until they do (`unresolved`). Needs an admin of the environment.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The environment.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"environment": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{envValidator()},
				MarkdownDescription: "The environment.",
			},
			"mode": schema.StringAttribute{
				Required: true, Validators: []validator.String{stringvalidator.OneOf("observe", "enforce")},
				MarkdownDescription: "`observe` (nothing blocked; what would be is shown) or `enforce`. No resource is `off`.",
			},
			"intra_service": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Replicas of one service reach each other on every port (default true).",
			},
			"generation":     schema.Int64Attribute{Computed: true, MarkdownDescription: "The policy's generation (the next change starts from it)."},
			"status":         computed("Each server's state, e.g. `enforced on 2 of 2 servers`."),
			"unresolved":     schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Names the rules use that no container holds on any server (`service:billing`): inert until they run."},
			"pending_job_id": computed("A change waiting for approval or running, if any."),
			"approve_url":    computed("Where approvers sign the waiting change."),
			"override_file":  overrideFileAttribute(),
		},
		Blocks: map[string]schema.Block{
			"rule": schema.SetNestedBlock{
				MarkdownDescription: "One allowed path: the containers of `from` may open `protocol` connections to `to` on `ports`. At most 256, one per (from, to, to_type, protocol).",
				NestedObject: schema.NestedBlockObject{Attributes: map[string]schema.Attribute{
					"from": schema.StringAttribute{Required: true, Validators: []validator.String{nameValidator()}, MarkdownDescription: "The service that connects."},
					"to": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.RegexMatches(dbOrServiceRe, "a service name (lower case, digits, hyphens) or a database name (lower case, digits, underscores)")},
						MarkdownDescription: "The service or database it connects to."},
					"to_type": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("service"), Validators: []validator.String{stringvalidator.OneOf("service", "database")},
						MarkdownDescription: "`service` (default) or `database`."},
					"protocol": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf("tcp", "udp")}, MarkdownDescription: "`tcp` or `udp`."},
					"ports":    schema.SetAttribute{Required: true, ElementType: types.StringType, MarkdownDescription: "Ports (`\"5432\"`) or ranges (`\"9000-9010\"`), at most 16, neither overlapping nor touching."},
				}},
			},
		},
	}
}

func (m *serviceRulesModel) want(ctx context.Context) (rulesWant, diag.Diagnostics) {
	w := rulesWant{Mode: m.Mode.ValueString(), IntraService: true, Override: overrides(m.OverrideFile)}
	if known(m.IntraService) {
		w.IntraService = m.IntraService.ValueBool()
	}
	var rules []serviceRuleModel
	var diags diag.Diagnostics
	if known(m.Rules) {
		diags.Append(m.Rules.ElementsAs(ctx, &rules, false)...)
	}
	for _, r := range rules {
		x := rulesRuleAPI{From: r.From.ValueString(), To: r.To.ValueString(), ToType: r.ToType.ValueString(), Protocol: r.Protocol.ValueString()}
		if x.ToType == "" {
			x.ToType = "service"
		}
		diags.Append(r.Ports.ElementsAs(ctx, &x.Ports, false)...)
		w.Rules = append(w.Rules, x)
	}
	return w, diags
}

func (r *serviceRulesResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m serviceRulesModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !known(m.Rules) {
		return
	}
	var rules []serviceRuleModel
	resp.Diagnostics.Append(m.Rules.ElementsAs(ctx, &rules, false)...)
	seen := map[string]bool{}
	for _, x := range rules {
		if !known(x.From) || !known(x.To) || !known(x.Protocol) || !known(x.Ports) {
			continue
		}
		toType := "service"
		if known(x.ToType) {
			toType = x.ToType.ValueString()
		}
		if toType == "service" && x.From.ValueString() == x.To.ValueString() {
			resp.Diagnostics.AddAttributeError(path.Root("rule"), "A service reaches its own replicas through intra_service", fmt.Sprintf("remove the rule from %s to itself; intra_service decides whether its replicas reach each other", x.From.ValueString()))
		}
		if toType == "database" && strings.Contains(x.To.ValueString(), "-") || toType == "service" && strings.Contains(x.To.ValueString(), "_") {
			resp.Diagnostics.AddAttributeError(path.Root("rule"), "Not a "+toType+" name", fmt.Sprintf("%q: service names use hyphens, database names underscores; set to_type", x.To.ValueString()))
		}
		k := x.From.ValueString() + "|" + toType + "|" + x.To.ValueString() + "|" + x.Protocol.ValueString()
		if seen[k] {
			resp.Diagnostics.AddAttributeError(path.Root("rule"), "Two rules for one path", fmt.Sprintf("%s → %s (%s): merge their ports into one rule block", x.From.ValueString(), x.To.ValueString(), x.Protocol.ValueString()))
		}
		seen[k] = true
		var ports []string
		resp.Diagnostics.Append(x.Ports.ElementsAs(ctx, &ports, false)...)
		if len(ports) == 0 || len(ports) > 16 {
			resp.Diagnostics.AddAttributeError(path.Root("rule"), "Ports", "name between 1 and 16 ports or ranges")
		} else if err := rulePorts(ports); err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("rule"), "Ports", fmt.Sprintf("%s → %s: %v", x.From.ValueString(), x.To.ValueString(), err))
		}
	}
	if len(rules) > 256 {
		resp.Diagnostics.AddAttributeError(path.Root("rule"), "Too many rules", "at most 256 rules per environment")
	}
}

func (r *serviceRulesResource) view(ctx context.Context, env string) (*rulesAPI, error) {
	var v rulesAPI
	if err := r.c.Get(ctx, client.OpGetNetworkServiceRules, client.Params{"env": env}, nil, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

func (v *rulesAPI) waiting() (string, bool) {
	if p := v.Pending; p != nil && (p.State == "pending_approval" || p.State == "running") && len(p.Jobs) > 0 {
		return p.Jobs[0].JobID, true
	}
	return "", false
}

// change makes the environment's policy want (wantMode "off" for destroy): nothing when it already is; the waiting
// change when that is want; otherwise a new PUT with if_generation, waited for through its approval and its run.
func (r *serviceRulesResource) change(ctx context.Context, env string, w rulesWant, planned *int64) (*rulesAPI, error) {
	v, err := r.view(ctx, env)
	if err != nil {
		return nil, err
	}
	job, waiting := v.waiting()
	if waiting {
		p := v.Pending.Policy
		if p == nil || !w.same(p.Mode, p.IntraService, p.Rules) {
			msg := fmt.Sprintf("another change of the service rules of %s is waiting for approval or running (job %s), and one change waits at a time. Approve or reject it, or let it expire, then apply again. Nothing was sent.", env, job)
			var j client.Job
			if r.c.Get(ctx, client.OpGetJob, client.Params{"job": job}, nil, &j) == nil && j.ApproveURL != "" {
				msg += " Approve it at " + j.ApproveURL + "."
			}
			return nil, errors.New(msg)
		}
		ids := []string{}
		for _, j := range v.Pending.Jobs {
			ids = append(ids, j.JobID)
		}
		if err := r.c.WaitJobs(ctx, ids); err != nil {
			return nil, rulesJobErr(err)
		}
		return r.view(ctx, env)
	}
	if planned != nil && v.Generation != *planned {
		return nil, fmt.Errorf("the service rules of %s changed outside this configuration since the plan (generation %d then, %d now): run plan again and decide. Nothing was sent", env, *planned, v.Generation)
	}
	if w.same(v.Mode, v.IntraService, v.Rules) {
		return v, nil
	}
	rules := sortRules(w.Rules)
	if rules == nil {
		rules = []rulesRuleAPI{}
	}
	body := map[string]any{"mode": w.Mode, "intra_service": w.IntraService, "rules": rules, "if_generation": v.Generation}
	if w.Override {
		body["override_file"] = true
	}
	var out struct {
		JobIDs []string `json:"job_ids"`
	}
	appr, err := r.c.Do(ctx, client.OpSetNetworkServiceRules, client.Params{"env": env}, body, &out)
	var ae *client.Error
	if errors.As(err, &ae) && ae.Status == 409 && ae.File != nil {
		return nil, fmt.Errorf("the service rules of %s: %s", env, fileOwnedDetail(ae.File))
	}
	if errors.As(err, &ae) && ae.Status == 409 && strings.HasPrefix(ae.Message, "service_rules_generation_conflict") {
		return nil, fmt.Errorf("the service rules of %s changed between this read and the change (generation %d was read): run plan again and decide. Nothing was sent", env, v.Generation)
	}
	if err != nil {
		return nil, err
	}
	ids := out.JobIDs
	if appr != nil {
		ids = appr.JobIDs()
	}
	if err := r.c.WaitJobs(ctx, ids); err != nil {
		return nil, rulesJobErr(err)
	}
	return r.view(ctx, env)
}

func rulesJobErr(err error) error {
	var je *client.JobError
	if !errors.As(err, &je) || je.State == "" || strings.HasPrefix(je.Detail, "not final within") {
		return err
	}
	why := je.Detail
	if why == "" {
		why = "no reason given (see the job in the console)"
	}
	return fmt.Errorf("a server's agent did not apply the service rules (job %s %s): %s. The rules in force are unchanged on that server (the agent refuses before it changes anything)", je.JobID, je.State, why)
}

func (r *serviceRulesResource) fill(ctx context.Context, m *serviceRulesModel, v *rulesAPI, read bool, diags *diag.Diagnostics) {
	m.ID = types.StringValue(m.Environment.ValueString())
	if read {
		m.Mode = types.StringValue(v.Mode)
		m.IntraService = types.BoolValue(v.IntraService)
		elems := []attr.Value{}
		for _, x := range v.Rules {
			ports := []attr.Value{}
			for _, p := range x.Ports {
				ports = append(ports, types.StringValue(p))
			}
			ps, d := types.SetValue(types.StringType, ports)
			diags.Append(d...)
			o, d := types.ObjectValue(ruleAttrTypes, map[string]attr.Value{"from": types.StringValue(x.From), "to": types.StringValue(x.To), "to_type": types.StringValue(x.ToType), "protocol": types.StringValue(x.Protocol), "ports": ps})
			diags.Append(d...)
			elems = append(elems, o)
		}
		s, d := types.SetValue(types.ObjectType{AttrTypes: ruleAttrTypes}, elems)
		diags.Append(d...)
		m.Rules = s
	}
	m.Generation = types.Int64Value(v.Generation)
	states := map[string]int{}
	for _, s := range v.Servers {
		states[s.State]++
	}
	var parts []string
	for _, k := range []string{"enforced", "observing", "error", "off"} {
		if n := states[k]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s on %d of %d servers", k, n, len(v.Servers)))
		}
	}
	if len(parts) == 0 {
		parts = []string{"no server yet"}
	}
	m.Status = types.StringValue(strings.Join(parts, ", "))
	un := []attr.Value{}
	for _, u := range v.Unresolved {
		un = append(un, types.StringValue(u))
	}
	l, d := types.ListValue(types.StringType, un)
	diags.Append(d...)
	m.Unresolved = l
	m.PendingJob, m.ApproveURL = types.StringNull(), types.StringNull()
	if job, ok := v.waiting(); ok {
		m.PendingJob = types.StringValue(job)
		var j client.Job
		if r.c.Get(ctx, client.OpGetJob, client.Params{"job": job}, nil, &j) == nil && j.ApproveURL != "" {
			m.ApproveURL = types.StringValue(j.ApproveURL)
		}
		diags.AddWarning("A change of the service rules is waiting", fmt.Sprintf("job %s waits for approval or runs; the rules in force are shown until it is applied", job))
	}
	for _, s := range v.Servers {
		if s.State == "error" {
			diags.AddWarning("A server cannot keep the service rules", fmt.Sprintf("server %s reports an error (see Environment → Who can talk to whom); traffic between its enforced containers is blocked meanwhile", s.AgentID))
		}
	}
}

func (r *serviceRulesResource) apply(ctx context.Context, m *serviceRulesModel, planned *int64, diags *diag.Diagnostics, summary string) {
	w, d := m.want(ctx)
	diags.Append(d...)
	if diags.HasError() {
		return
	}
	v, err := r.change(ctx, m.Environment.ValueString(), w, planned)
	if err != nil {
		fail(diags, summary, err)
		return
	}
	r.fill(ctx, m, v, false, diags)
}

func (r *serviceRulesResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m serviceRulesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, &m, nil, &resp.Diagnostics, "Setting the service rules failed")
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serviceRulesResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m serviceRulesModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	v, err := r.view(ctx, m.Environment.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // the environment is gone
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the service rules failed", err)
		return
	}
	if v.Mode == "off" {
		resp.State.RemoveResource(ctx) // turned off outside Terraform: planned again
		return
	}
	r.fill(ctx, &m, v, true, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serviceRulesResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, prior serviceRulesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var planned *int64
	if known(prior.Generation) {
		g := prior.Generation.ValueInt64()
		planned = &g
	}
	r.apply(ctx, &m, planned, &resp.Diagnostics, "Changing the service rules failed")
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serviceRulesResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m serviceRulesModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.change(ctx, m.Environment.ValueString(), rulesWant{Mode: "off", IntraService: true, Override: overrides(m.OverrideFile)}, nil); err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Turning the service rules off failed", err)
	}
}

func (r *serviceRulesResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !envRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", fmt.Sprintf("expected an environment name, got %q", req.ID))
		return
	}
	for k, v := range map[string]string{"environment": req.ID, "id": req.ID} {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(k), v)...)
	}
}
