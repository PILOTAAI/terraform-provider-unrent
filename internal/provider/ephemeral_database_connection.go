package provider

// P22 phase B (docs/terraform-v2.md §3.B): the ephemeral unrent_database_connection. Connection details of a database
// with external access on (docs/data.md §12), for another provider (postgresql, mysql, redis, …) to use, without ever
// being stored: ephemeral resources (Terraform 1.10+, OpenTofu 1.11+) are opened on each run and never written to the
// plan or the state.
//
// Each open makes a one-time age X25519 identity here, in the provider's memory, and asks the API for the reveal
// (db.external.reveal: destructive, so a person approves it with a passkey in the console, on this exact recipient;
// the provider waits and never approves). The server seals the external user's password to that recipient; the
// control plane hands the ciphertext out once, to this token only, and forgets it. Only this process can open it.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var (
	_ ephemeral.EphemeralResource              = (*databaseConnectionEphemeral)(nil)
	_ ephemeral.EphemeralResourceWithConfigure = (*databaseConnectionEphemeral)(nil)
	_ ephemeral.EphemeralResourceWithClose     = (*databaseConnectionEphemeral)(nil)
)

const databaseCAPathPrivateKey = "database_ca_path"

type databaseConnectionEphemeral struct{ base }

func newDatabaseConnectionEphemeral() ephemeral.EphemeralResource {
	return &databaseConnectionEphemeral{}
}

type databaseConnectionModel struct {
	Environment       types.String `tfsdk:"environment"`
	Name              types.String `tfsdk:"name"`
	Engine            types.String `tfsdk:"engine"`
	Host              types.String `tfsdk:"host"`
	Hosts             types.List   `tfsdk:"hosts"`
	Port              types.Int64  `tfsdk:"port"`
	User              types.String `tfsdk:"user"`
	Password          types.String `tfsdk:"password"`
	DatabaseName      types.String `tfsdk:"database_name"`
	Access            types.String `tfsdk:"access"`
	URL               types.String `tfsdk:"url"`
	CACertificate     types.String `tfsdk:"ca_certificate"`
	FingerprintSHA256 types.String `tfsdk:"fingerprint_sha256"`
}

// connectionAPI is getDatabaseConnection's answer (component DatabaseConnection).
type connectionAPI struct {
	Env          string   `json:"env"`
	Database     string   `json:"database"`
	Engine       string   `json:"engine"`
	JobID        string   `json:"job_id"`
	State        string   `json:"state"`
	Scheme       *string  `json:"scheme"`
	Hosts        []string `json:"hosts"`
	Port         int64    `json:"port"`
	User         string   `json:"user"`
	DatabaseName *string  `json:"database_name"`
	Access       string   `json:"access"`
	TLS          *struct {
		FingerprintSHA256 string `json:"fingerprint_sha256"`
		Certificate       string `json:"certificate"`
	} `json:"tls"`
	Sealed *string `json:"sealed"`
	Error  *string `json:"error"`
}

func (e *databaseConnectionEphemeral) Metadata(_ context.Context, req ephemeral.MetadataRequest, resp *ephemeral.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_connection"
}

func (e *databaseConnectionEphemeral) Configure(_ context.Context, req ephemeral.ConfigureRequest, resp *ephemeral.ConfigureResponse) {
	e.configure(req.ProviderData, &resp.Diagnostics)
}

func (e *databaseConnectionEphemeral) Schema(_ context.Context, _ ephemeral.SchemaRequest, resp *ephemeral.SchemaResponse) {
	computed := func(d string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: d}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The external connection of a database (Postgres, MySQL, MariaDB, Valkey or Redis) with external access on, for another provider to use. It is never stored: an ephemeral resource (Terraform 1.10+, OpenTofu 1.11+) is opened on every plan and apply and is never in the plan or the state. **Each open waits for a person's passkey** (the password reveal is a destructive job, approved in the console on a one-time key this provider makes for that open; the provider never approves). The server seals the external user's password to that key, the API hands it out once to this token only (a CI token only in its own environment) and audits it (`database.connection.read`). Turn external access on in the console first (Databases → External access); the user is the dedicated `<db>_ext` user with the access chosen there, reachable only from the listed networks, over TLS.",
		Attributes: map[string]schema.Attribute{
			"environment":        schema.StringAttribute{Required: true, Validators: []validator.String{envValidator()}},
			"name":               schema.StringAttribute{Required: true, MarkdownDescription: "The database's name.", Validators: []validator.String{dbValidator()}},
			"engine":             computed("postgres, mysql, mariadb, valkey or redis."),
			"host":               computed("The server's first public address."),
			"hosts":              schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Every public address of the server."},
			"port":               schema.Int64Attribute{Computed: true, MarkdownDescription: "The external port."},
			"user":               computed("The dedicated external user (`<db>_ext`)."),
			"password":           schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "The external user's password, opened in the provider's memory."},
			"database_name":      computed("The database to connect to (Postgres, MySQL, MariaDB; null for Valkey and Redis)."),
			"access":             computed("`read_only` or `read_write`, as set in the console."),
			"url":                schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "A connection URL with the password and a provider-managed, short-lived CA file. Hostname and certificate verification are mandatory (`sslmode=verify-full`, `ssl-mode=VERIFY_IDENTITY`, or the equivalent for Redis)."},
			"ca_certificate":     computed("The PEM certificate the engine presents. The provider also writes it to a mode-0600 temporary file for the lifetime of this ephemeral resource and removes it on close."),
			"fingerprint_sha256": computed("The certificate's SHA-256 fingerprint."),
		},
	}
}

func (e *databaseConnectionEphemeral) Open(ctx context.Context, req ephemeral.OpenRequest, resp *ephemeral.OpenResponse) {
	var m databaseConnectionModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if e.c == nil {
		resp.Diagnostics.AddError("Provider not configured", "unrent_database_connection needs a configured provider")
		return
	}
	p := client.Params{"env": m.Environment.ValueString(), "db": m.Name.ValueString()}
	what := m.Environment.ValueString() + "/" + m.Name.ValueString()
	conn, password, err := e.reveal(ctx, p)
	if err != nil {
		fail(&resp.Diagnostics, "Connection of database "+what, err)
		return
	}
	if conn.TLS == nil || strings.TrimSpace(conn.TLS.Certificate) == "" || strings.TrimSpace(conn.TLS.FingerprintSHA256) == "" {
		resp.Diagnostics.AddError("Connection of database "+what, "the API did not provide a pinned TLS certificate and fingerprint")
		return
	}
	caPath, err := writeEphemeralDatabaseCA(conn.TLS.Certificate)
	if err != nil {
		fail(&resp.Diagnostics, "Pin TLS for database "+what, err)
		return
	}
	cleanupCA := true
	defer func() {
		if cleanupCA {
			_ = removeEphemeralDatabaseCA(caPath)
		}
	}()
	// Private state values are JSON, even when the value is only a string. Storing
	// the path as raw bytes makes Terraform Plugin Framework reject the open with
	// "JSON Invalid" before Close can remove the temporary CA.
	privateCAPath, err := json.Marshal(caPath)
	if err != nil {
		resp.Diagnostics.AddError("Pin TLS for database "+what, "the temporary CA path could not be recorded")
		return
	}
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, databaseCAPathPrivateKey, privateCAPath)...)
	if resp.Diagnostics.HasError() {
		return
	}
	m.Engine = types.StringValue(conn.Engine)
	hosts, d := types.ListValueFrom(ctx, types.StringType, conn.Hosts)
	resp.Diagnostics.Append(d...)
	m.Hosts = hosts
	m.Host = types.StringNull()
	if len(conn.Hosts) > 0 {
		m.Host = types.StringValue(conn.Hosts[0])
	}
	m.Port = types.Int64Value(conn.Port)
	m.User = types.StringValue(conn.User)
	m.Password = types.StringValue(password)
	m.DatabaseName = types.StringPointerValue(conn.DatabaseName)
	m.Access = types.StringValue(conn.Access)
	m.CACertificate, m.FingerprintSHA256 = types.StringNull(), types.StringNull()
	if conn.TLS != nil {
		m.CACertificate = types.StringValue(conn.TLS.Certificate)
		m.FingerprintSHA256 = types.StringValue(conn.TLS.FingerprintSHA256)
	}
	m.URL = types.StringNull()
	if u := connectionURL(conn, password, caPath); u != "" {
		m.URL = types.StringValue(u)
	}
	resp.Diagnostics.Append(resp.Result.Set(ctx, &m)...)
	if !resp.Diagnostics.HasError() {
		cleanupCA = false
	}
}

// Close removes the only on-disk material created by Open. The password is never written.
func (e *databaseConnectionEphemeral) Close(ctx context.Context, req ephemeral.CloseRequest, resp *ephemeral.CloseResponse) {
	b, diags := req.Private.GetKey(ctx, databaseCAPathPrivateKey)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() || len(b) == 0 {
		return
	}
	caPath, err := decodeDatabaseCAPath(b)
	if err != nil {
		resp.Diagnostics.AddError("Remove temporary database CA", "the provider's private CA path is invalid; refusing to remove any file")
		return
	}
	if err := removeEphemeralDatabaseCA(caPath); err != nil && !os.IsNotExist(err) {
		fail(&resp.Diagnostics, "Remove temporary database CA", err)
	}
}

func decodeDatabaseCAPath(b []byte) (string, error) {
	var path string
	if err := json.Unmarshal(b, &path); err != nil || strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("invalid private CA path")
	}
	return path, nil
}

func writeEphemeralDatabaseCA(certificate string) (string, error) {
	dir, err := os.MkdirTemp("", "unrent-db-ca-")
	if err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.Remove(dir)
		return "", err
	}
	path := filepath.Join(dir, "ca.pem")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		_ = os.Remove(dir)
		return "", err
	}
	ok := false
	defer func() {
		_ = f.Close()
		if !ok {
			_ = os.Remove(path)
			_ = os.Remove(dir)
		}
	}()
	if _, err := io.WriteString(f, certificate); err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	ok = true
	return path, nil
}

func removeEphemeralDatabaseCA(path string) error {
	path = filepath.Clean(path)
	dir := filepath.Dir(path)
	if filepath.Base(path) != "ca.pem" || !strings.HasPrefix(filepath.Base(dir), "unrent-db-ca-") || filepath.Dir(dir) != filepath.Clean(os.TempDir()) {
		return fmt.Errorf("refusing to remove unexpected CA path %q", path)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Remove(dir)
}

// reveal asks for the connection with a one-time key, waits for the approval and the server, reads the answer once
// and opens the password. The identity never leaves this function.
func (e *databaseConnectionEphemeral) reveal(ctx context.Context, p client.Params) (*connectionAPI, string, error) {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		return nil, "", err
	}
	var asked struct {
		JobID string `json:"job_id"`
	}
	a, err := e.c.Do(ctx, client.OpRequestDatabaseConnection, p, map[string]any{"recipient": id.Recipient().String()}, &asked)
	if err != nil {
		return nil, "", err
	}
	job := asked.JobID
	if a != nil {
		job = a.JobID
	}
	if job == "" {
		return nil, "", fmt.Errorf("the API answered without a job")
	}
	if err := e.c.WaitJobs(ctx, []string{job}); err != nil {
		return nil, "", err
	}
	gp := client.Params{"env": p["env"], "db": p["db"], "job": job}
	var conn connectionAPI
	for i := 0; ; i++ {
		if err := e.c.Get(ctx, client.OpGetDatabaseConnection, gp, nil, &conn); err != nil {
			return nil, "", err
		}
		if conn.State != "pending" {
			break
		}
		// The job is final; its result reaches the database's record a moment later at most.
		if err := e.c.Tick(ctx, i); err != nil {
			return nil, "", err
		}
	}
	if conn.State != "ready" || conn.Sealed == nil {
		why := conn.State
		if conn.Error != nil && *conn.Error != "" {
			why += ": " + *conn.Error
		}
		return nil, "", fmt.Errorf("the password was not revealed (%s)", why)
	}
	password, err := openPassword(*conn.Sealed, id)
	if err != nil {
		return nil, "", err
	}
	return &conn, password, nil
}

// openPassword opens the server's {"password": …}, sealed to this open's one-time identity.
func openPassword(sealed string, id *age.X25519Identity) (string, error) {
	r, err := age.Decrypt(armor.NewReader(strings.NewReader(sealed)), id)
	if err != nil {
		return "", fmt.Errorf("the sealed password does not open with this run's key: %w", err)
	}
	b, err := io.ReadAll(io.LimitReader(r, 64<<10))
	if err != nil {
		return "", err
	}
	var v struct {
		Password string `json:"password"`
	}
	if err := json.Unmarshal(b, &v); err != nil || v.Password == "" {
		return "", fmt.Errorf("the server sealed something other than a password")
	}
	return v.Password, nil
}

// connectionURL builds the engine's URL (TLS required, as the engine requires it); "" without a scheme or a host.
func connectionURL(c *connectionAPI, password, caPath string) string {
	if c.Scheme == nil || len(c.Hosts) == 0 || caPath == "" {
		return ""
	}
	u := url.URL{Scheme: *c.Scheme, User: url.UserPassword(c.User, password), Host: net.JoinHostPort(c.Hosts[0], strconv.FormatInt(c.Port, 10))}
	if c.DatabaseName != nil {
		u.Path = "/" + *c.DatabaseName
	}
	switch *c.Scheme {
	case "postgresql":
		u.RawQuery = url.Values{"sslmode": {"verify-full"}, "sslrootcert": {caPath}}.Encode()
	case "mysql":
		u.RawQuery = url.Values{"ssl-mode": {"VERIFY_IDENTITY"}, "ssl-ca": {caPath}}.Encode()
	case "rediss":
		u.RawQuery = url.Values{"ssl_ca_certs": {caPath}, "ssl_check_hostname": {"true"}}.Encode()
	default:
		return ""
	}
	return u.String()
}
