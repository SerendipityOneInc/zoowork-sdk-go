package zoowork

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
)

// VaultRevisionOptions carries the stable write key and the revision to send
// as If-Match. Use the revision returned by the corresponding read or write.
type VaultRevisionOptions struct {
	IdempotencyKey string
	Revision       int
}

const vaultBetaHint = "Vault beta is not enabled for this account or environment, or this credential cannot use Vault; Vault needs a Platform API key"
const vaultSessionFieldsUnavailable = "vault.session_fields_unavailable"

// VaultBetaUnavailableError means Vault beta is unavailable with the current
// deployment or credential. errors.As can recover the original *Error.
type VaultBetaUnavailableError struct {
	cause *Error
}

func (e *VaultBetaUnavailableError) Error() string {
	return e.cause.Error() + " (" + vaultBetaHint + ")"
}
func (e *VaultBetaUnavailableError) Unwrap() error { return e.cause }

// IsVaultBetaUnavailable reports whether err indicates that the Vault beta is
// unavailable. A 404 from RevokeSessionVaultBinding may also indicate a missing
// Agent or Session and is not classified as a beta availability error.
func IsVaultBetaUnavailable(err error) bool {
	var unavailable *VaultBetaUnavailableError
	if errors.As(err, &unavailable) {
		return true
	}
	var response *Error
	return errors.As(err, &response) && hasVaultCode(response, vaultSessionFieldsUnavailable)
}

func hasVaultCode(response *Error, code string) bool {
	return response.Code == code || response.Type == code
}

func vaultSessionFailure(err error) error {
	var response *Error
	if errors.As(err, &response) && hasVaultCode(response, vaultSessionFieldsUnavailable) {
		return &VaultBetaUnavailableError{cause: response}
	}
	return err
}

func vaultFailure(err error, revokingSession bool) error {
	var response *Error
	if !errors.As(err, &response) || response.Status != http.StatusNotFound || !hasVaultCode(response, "service_api.not_found") {
		return err
	}
	if revokingSession {
		hinted := *response
		hinted.Message += " (the Agent or Session was not found for this key, or Vault beta is not enabled for this account or environment)"
		return &hinted
	}
	return &VaultBetaUnavailableError{cause: response}
}

const (
	VaultBindingRevoked    = "vault.binding_revoked"
	VaultBindingExpired    = "vault.binding_expired"
	VaultProfileRestricted = "vault.profile_restricted"
)

// VaultSessionErrorCode returns the dotted Vault binding code or an empty
// string. It recognizes both wire spellings and prefers a known top-level code
// to the nested error type.
func VaultSessionErrorCode(err error) string {
	var response *Error
	if !errors.As(err, &response) {
		return ""
	}
	code := response.Code
	if code == "" {
		var body struct {
			Code string `json:"code"`
		}
		if json.Unmarshal([]byte(response.BodySnippet), &body) == nil {
			code = body.Code
		}
	}
	if normalized := normalizeVaultSessionCode(code); normalized != "" {
		return normalized
	}
	return normalizeVaultSessionCode(response.Type)
}

func normalizeVaultSessionCode(code string) string {
	switch code {
	case VaultBindingRevoked, "vault_binding_revoked":
		return VaultBindingRevoked
	case VaultBindingExpired, "vault_binding_expired":
		return VaultBindingExpired
	case VaultProfileRestricted, "vault_profile_restricted":
		return VaultProfileRestricted
	default:
		return ""
	}
}

// VaultCredentialHealthState interprets a credential's health projection.
// Missing health returns an empty string. An unfamiliar state returns "unknown".
func VaultCredentialHealthState(credential Object) string {
	health := credential["health"]
	if health == nil {
		return ""
	}
	value, _ := nestedObject(health)["state"].(string)
	switch value {
	case "ok", "degraded", "expired", "reauthorization_required":
		return value
	default:
		return "unknown"
	}
}

func vaultPath(vaultID string) string {
	return "/vaults/" + pathSegment(vaultID)
}

func vaultCredentialPath(vaultID, credentialID string) string {
	return vaultPath(vaultID) + "/credentials/" + pathSegment(credentialID)
}

func (c *Client) vaultRequest(ctx context.Context, method, path string, query url.Values, body any, headers http.Header, revokingSession bool) (Object, error) {
	result := Object{}
	if err := c.json(ctx, method, path, query, body, headers, &result); err != nil {
		return nil, vaultFailure(err, revokingSession)
	}
	return result, nil
}

func (c *Client) vaultWrite(ctx context.Context, path string, body any, key string, revision *int, revokingSession bool) (Object, error) {
	if key == "" {
		return nil, errors.New("zoowork: idempotency key is required for a Vault write")
	}
	headers := http.Header{}
	headers.Set("Idempotency-Key", key)
	if revision != nil {
		headers.Set("If-Match", strconv.Itoa(*revision))
	}
	return c.vaultRequest(ctx, http.MethodPost, path, nil, body, headers, revokingSession)
}

// CreateVault creates an Organization or Project Vault. Vault APIs are beta.
func (c *Client) CreateVault(ctx context.Context, input Object, idempotencyKey string) (Object, error) {
	return c.vaultWrite(ctx, "/vaults", input, idempotencyKey, nil, false)
}

// ListVaults reads one Vault page using cursor, limit, status and scope filters.
func (c *Client) ListVaults(ctx context.Context, query url.Values) (Object, error) {
	return c.vaultRequest(ctx, http.MethodGet, "/vaults", query, nil, nil, false)
}

// GetVault reads a Vault by its public ID.
func (c *Client) GetVault(ctx context.Context, vaultID string) (Object, error) {
	return c.vaultRequest(ctx, http.MethodGet, vaultPath(vaultID), nil, nil, nil, false)
}

// UpdateVault renames a Vault or replaces its metadata.
func (c *Client) UpdateVault(ctx context.Context, vaultID string, input Object, opts VaultRevisionOptions) (Object, error) {
	return c.vaultWrite(ctx, vaultPath(vaultID)+"/update", input, opts.IdempotencyKey, &opts.Revision, false)
}

// ArchiveVault archives a Vault. Sessions using it are refused on their next call.
func (c *Client) ArchiveVault(ctx context.Context, vaultID string, opts VaultRevisionOptions) (Object, error) {
	return c.vaultWrite(ctx, vaultPath(vaultID)+"/archive", nil, opts.IdempotencyKey, &opts.Revision, false)
}

// DeleteVault deletes a Vault.
func (c *Client) DeleteVault(ctx context.Context, vaultID string, opts VaultRevisionOptions) error {
	_, err := c.vaultWrite(ctx, vaultPath(vaultID)+"/delete", nil, opts.IdempotencyKey, &opts.Revision, false)
	return err
}

// CreateVaultCredential stores a credential. Its response contains no secret.
func (c *Client) CreateVaultCredential(ctx context.Context, vaultID string, input Object, idempotencyKey string) (Object, error) {
	return c.vaultWrite(ctx, vaultPath(vaultID)+"/credentials", input, idempotencyKey, nil, false)
}

// ListVaultCredentials reads one credential page using cursor, limit and status.
func (c *Client) ListVaultCredentials(ctx context.Context, vaultID string, query url.Values) (Object, error) {
	return c.vaultRequest(ctx, http.MethodGet, vaultPath(vaultID)+"/credentials", query, nil, nil, false)
}

// GetVaultCredential reads a credential, including its health when available.
func (c *Client) GetVaultCredential(ctx context.Context, vaultID, credentialID string) (Object, error) {
	return c.vaultRequest(ctx, http.MethodGet, vaultCredentialPath(vaultID, credentialID), nil, nil, nil, false)
}

// UpdateVaultCredential renames a credential or rotates its secret.
func (c *Client) UpdateVaultCredential(ctx context.Context, vaultID, credentialID string, input Object, opts VaultRevisionOptions) (Object, error) {
	return c.vaultWrite(ctx, vaultCredentialPath(vaultID, credentialID)+"/update", input, opts.IdempotencyKey, &opts.Revision, false)
}

// ArchiveVaultCredential archives a credential. Sessions using it are refused
// on their next call.
func (c *Client) ArchiveVaultCredential(ctx context.Context, vaultID, credentialID string, opts VaultRevisionOptions) (Object, error) {
	return c.vaultWrite(ctx, vaultCredentialPath(vaultID, credentialID)+"/archive", nil, opts.IdempotencyKey, &opts.Revision, false)
}

// DeleteVaultCredential deletes a credential.
func (c *Client) DeleteVaultCredential(ctx context.Context, vaultID, credentialID string, opts VaultRevisionOptions) error {
	_, err := c.vaultWrite(ctx, vaultCredentialPath(vaultID, credentialID)+"/delete", nil, opts.IdempotencyKey, &opts.Revision, false)
	return err
}

// ValidateVaultCredential probes the credential's MCP server without storing
// any changes.
func (c *Client) ValidateVaultCredential(ctx context.Context, vaultID, credentialID string) (Object, error) {
	return c.vaultRequest(ctx, http.MethodPost, vaultCredentialPath(vaultID, credentialID)+"/validate", nil, nil, nil, false)
}

// RevokeSessionVaultBinding revokes one Session's Vault binding.
func (c *Client) RevokeSessionVaultBinding(ctx context.Context, agentID, sessionID string, opts VaultRevisionOptions) (Object, error) {
	return c.vaultWrite(ctx, sessionPath(agentID, sessionID)+"/vault-binding/revoke", nil, opts.IdempotencyKey, &opts.Revision, true)
}

// CreateVaultOffboarding enqueues a durable, possibly multi-Session revocation.
// Poll GetVaultOffboarding and inspect every Session's terminal state.
func (c *Client) CreateVaultOffboarding(ctx context.Context, input Object, idempotencyKey string) (Object, error) {
	return c.vaultWrite(ctx, "/vault-offboardings", input, idempotencyKey, nil, false)
}

// GetVaultOffboarding reads an offboarding ledger by its ID.
func (c *Client) GetVaultOffboarding(ctx context.Context, offboardingID string) (Object, error) {
	return c.vaultRequest(ctx, http.MethodGet, "/vault-offboardings/"+pathSegment(offboardingID), nil, nil, nil, false)
}
