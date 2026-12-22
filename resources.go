package zoowork

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
)

// SkillListOptions filters one page of Skills.
type SkillListOptions struct {
	Scope *string
	Q     *string
	Page  *int
}

// SkillUploadOptions configures the multipart ZIP request. Scope is required for UploadSkill only.
type SkillUploadOptions struct {
	Scope          string
	FileName       *string
	Description    *string
	IdempotencyKey string
}

// ArtifactListOptions filters an Agent's artifacts.
type ArtifactListOptions struct {
	Page          *int
	Limit         *int
	SessionID     *string
	SourcePath    *string
	CreatedBefore *string
}

// GetSystemPrompt returns the current declaration and effective system prompt.
func (c *Client) GetSystemPrompt(ctx context.Context, agentID string) (Object, error) {
	return c.object(ctx, http.MethodGet, agentPath(agentID)+"/system-prompt", nil, nil)
}

// PreviewSystemPrompt renders a system prompt without creating a Session.
func (c *Client) PreviewSystemPrompt(ctx context.Context, agentID string, input Object) (Object, error) {
	return c.object(ctx, http.MethodPost, agentPath(agentID)+"/system-prompt:preview", nil, objectOrEmpty(input))
}

// UpgradeSystemPrompt changes the template pin using the supplied expected_config_version.
func (c *Client) UpgradeSystemPrompt(ctx context.Context, agentID string, input Object) (Object, error) {
	return c.object(ctx, http.MethodPost, agentPath(agentID)+":upgrade-system-prompt", nil, objectOrEmpty(input))
}

// UploadSkill registers a ZIP Skill and its first version.
func (c *Client) UploadSkill(ctx context.Context, zip io.Reader, options SkillUploadOptions) (Object, error) {
	return c.uploadSkill(ctx, "/skills", zip, options, &options.Scope)
}

// UploadSkillVersion registers a ZIP as a new version of an existing Skill.
func (c *Client) UploadSkillVersion(ctx context.Context, skillID string, zip io.Reader, options SkillUploadOptions) (Object, error) {
	return c.uploadSkill(ctx, "/skills/"+pathSegment(skillID)+"/versions", zip, options, nil)
}

func (c *Client) uploadSkill(ctx context.Context, path string, zip io.Reader, options SkillUploadOptions, scope *string) (Object, error) {
	if zip == nil {
		return nil, errors.New("zoowork: a ZIP reader is required")
	}
	filename := "skill.zip"
	if options.FileName != nil {
		filename = *options.FileName
	}
	var data bytes.Buffer
	form := multipart.NewWriter(&data)
	fileHeaders := make(textproto.MIMEHeader)
	fileHeaders.Set("Content-Disposition", multipart.FileContentDisposition("files[]", filename))
	fileHeaders.Set("Content-Type", "application/zip")
	file, err := form.CreatePart(fileHeaders)
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(file, zip); err != nil {
		return nil, err
	}
	if options.Description != nil {
		if err := form.WriteField("description", *options.Description); err != nil {
			return nil, err
		}
	}
	if scope != nil {
		if err := form.WriteField("scope", *scope); err != nil {
			return nil, err
		}
	}
	if err := form.Close(); err != nil {
		return nil, err
	}
	headers := http.Header{"Content-Type": {form.FormDataContentType()}}
	if options.IdempotencyKey != "" {
		headers.Set("Idempotency-Key", options.IdempotencyKey)
	}
	response, err := c.request(ctx, http.MethodPost, path, nil, &data, headers)
	if err != nil {
		return nil, err
	}
	result := Object{}
	if err := decodeResponse(response, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// ListSkills reads one page of the visible Skill catalog.
func (c *Client) ListSkills(ctx context.Context, options SkillListOptions) ([]Object, error) {
	query := make(url.Values)
	setString(query, "scope", options.Scope)
	setString(query, "q", options.Q)
	setInt(query, "page", options.Page)
	return c.getObjects(ctx, "/skills", query, "skills")
}

// DeleteSkill deletes the Skill registry record.
func (c *Client) DeleteSkill(ctx context.Context, skillID string) error {
	return c.json(ctx, http.MethodDelete, "/skills/"+pathSegment(skillID), nil, nil, nil, nil)
}

// ListArtifacts returns an Artifact library page. The Agent adds library files
// with deliver_files (artifact_publish on legacy deployments).
func (c *Client) ListArtifacts(ctx context.Context, agentID string, options ArtifactListOptions) (Object, error) {
	query, err := c.ownershipSelectors(ctx, agentID)
	if err != nil {
		return nil, err
	}
	setInt(query, "page", options.Page)
	setInt(query, "limit", options.Limit)
	setString(query, "session_id", options.SessionID)
	setString(query, "source_path", options.SourcePath)
	setString(query, "created_before", options.CreatedBefore)
	result, err := c.object(ctx, http.MethodGet, agentPath(agentID)+"/artifacts", query, nil)
	if err == nil && result["artifacts"] == nil {
		result["artifacts"] = []Object{}
	}
	return result, err
}

// GetArtifact reads an Artifact's metadata.
func (c *Client) GetArtifact(ctx context.Context, agentID, artifactID string) (Object, error) {
	return c.artifactRequest(ctx, http.MethodGet, agentID, artifactID, "")
}

// DownloadArtifact requests a download URL for an Artifact.
func (c *Client) DownloadArtifact(ctx context.Context, agentID, artifactID string) (Object, error) {
	return c.artifactRequest(ctx, http.MethodPost, agentID, artifactID, ":download")
}

// DeleteArtifact deletes an Artifact and returns the service receipt.
func (c *Client) DeleteArtifact(ctx context.Context, agentID, artifactID string) (Object, error) {
	return c.artifactRequest(ctx, http.MethodDelete, agentID, artifactID, "")
}

func (c *Client) artifactRequest(ctx context.Context, method, agentID, artifactID, suffix string) (Object, error) {
	query, err := c.ownershipSelectors(ctx, agentID)
	if err != nil {
		return nil, err
	}
	return c.object(ctx, method, agentPath(agentID)+"/artifacts/"+pathSegment(artifactID)+suffix, query, nil)
}

func (c *Client) ownershipSelectors(ctx context.Context, agentID string) (url.Values, error) {
	c.ownershipMu.Lock()
	cached := c.ownershipByAgent[agentID]
	c.ownershipMu.Unlock()
	if cached != nil {
		return maps.Clone(cached), nil
	}
	agent, err := c.GetAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	ownership := nestedObject(agent["ownership"])
	owner, _ := ownership["owner_uid"].(string)
	org, _ := ownership["org_id"].(string)
	if owner == "" || org == "" {
		return nil, &Error{Status: http.StatusInternalServerError, Type: "ownership_unavailable",
			Message: "Agent projection did not provide the file and artifact ownership selectors"}
	}
	selectors := url.Values{"owner_uid": {owner}, "org_id": {org}}
	c.ownershipMu.Lock()
	c.ownershipByAgent[agentID] = selectors
	c.ownershipMu.Unlock()
	return maps.Clone(selectors), nil
}

// ListSchedules returns the Agent's schedules.
func (c *Client) ListSchedules(ctx context.Context, agentID string) ([]Object, error) {
	return c.getObjects(ctx, agentPath(agentID)+"/schedules", nil, "schedules")
}

// CreateSchedule creates a schedule and returns its receipt.
func (c *Client) CreateSchedule(ctx context.Context, agentID string, input Object, idempotencyKey string) (Object, error) {
	return c.writeObject(ctx, http.MethodPost, agentPath(agentID)+"/schedules", input, idempotencyKey)
}

// GetSchedule reads a schedule by its full schedule ID as returned by the service.
func (c *Client) GetSchedule(ctx context.Context, agentID, scheduleID string) (Object, error) {
	return c.object(ctx, http.MethodGet, schedulePath(agentID, scheduleID), nil, nil)
}

// UpdateSchedule updates the schedule's mutable declaration.
func (c *Client) UpdateSchedule(ctx context.Context, agentID, scheduleID string, input Object) (Object, error) {
	body := maps.Clone(objectOrEmpty(input))
	for _, name := range []string{
		"sessionTarget", "scheduleSpec", "execution", "originMetadata", "contextSnapshot", "creatorPrincipalRef",
	} {
		delete(body, name)
	}
	return c.object(ctx, http.MethodPut, schedulePath(agentID, scheduleID), nil, body)
}

// DeleteSchedule deletes a schedule.
func (c *Client) DeleteSchedule(ctx context.Context, agentID, scheduleID string) error {
	return c.json(ctx, http.MethodDelete, schedulePath(agentID, scheduleID), nil, nil, nil, nil)
}

// TriggerSchedule requests an immediate schedule trigger.
func (c *Client) TriggerSchedule(ctx context.Context, agentID, scheduleID string) (Object, error) {
	result, err := c.object(ctx, http.MethodPost, schedulePath(agentID, scheduleID)+"/trigger", nil, nil)
	if err == nil && result["triggered"] == nil {
		result["triggered"] = false
	}
	return result, err
}

// ListScheduleRuns returns the schedule's run history.
func (c *Client) ListScheduleRuns(ctx context.Context, agentID, scheduleID string, limit *int) ([]Object, error) {
	query := make(url.Values)
	setInt(query, "limit", limit)
	return c.getObjects(ctx, schedulePath(agentID, scheduleID)+"/runs", query, "runs")
}

func schedulePath(agentID, scheduleID string) string {
	return agentPath(agentID) + "/schedules/" + pathSegment(scheduleID)
}

func sessionsPath(agentID string) string { return agentPath(agentID) + "/sessions" }

// Wake asks the Agent to handle a message immediately or on its next heartbeat.
//
// Deprecated: Engine removed POST /v1/agents/{id}/wake in
// SerendipityOneInc/zooclaw-engine#3268, so calls return a 404 error. Use
// TriggerSchedule or a one-shot "at" schedule via CreateSchedule instead.
func (c *Client) Wake(ctx context.Context, agentID string, input Object) (Object, error) {
	return c.object(ctx, http.MethodPost, agentPath(agentID)+"/wake", nil, objectOrEmpty(input))
}

// ListEnvironments reads one page of visible Environments.
func (c *Client) ListEnvironments(ctx context.Context, page *int) ([]Object, error) {
	query := make(url.Values)
	setInt(query, "page", page)
	return c.getObjects(ctx, "/environments", query, "environments")
}

// GetEnvironment reads an Environment's projection.
func (c *Client) GetEnvironment(ctx context.Context, environmentID string) (Object, error) {
	return c.object(ctx, http.MethodGet, environmentPath(environmentID), nil, nil)
}

// CreateEnvironment creates an Environment. Input is the resource and ownership envelope.
func (c *Client) CreateEnvironment(ctx context.Context, input Object, idempotencyKey string) (Object, error) {
	return c.writeObject(ctx, http.MethodPost, "/environments", input, idempotencyKey)
}

// ArchiveEnvironment archives an Environment.
func (c *Client) ArchiveEnvironment(ctx context.Context, environmentID string) (Object, error) {
	return c.object(ctx, http.MethodPost, environmentPath(environmentID)+"%3Aarchive", nil, nil)
}

// CreateEnvironmentVersion requests a new immutable Environment build from config.
func (c *Client) CreateEnvironmentVersion(ctx context.Context, environmentID string, config Object, idempotencyKey string) (Object, error) {
	body := Object{"resource": Object{"config": objectOrEmpty(config)}}
	return c.writeObject(ctx, http.MethodPost, environmentPath(environmentID)+"/versions", body, idempotencyKey)
}

// GetEnvironmentVersion reads an Environment version and its build status.
func (c *Client) GetEnvironmentVersion(ctx context.Context, environmentID string, version int, resourceClass *string) (Object, error) {
	query := make(url.Values)
	setString(query, "resource_class", resourceClass)
	path := environmentPath(environmentID) + "/versions/" + strconv.Itoa(version)
	return c.object(ctx, http.MethodGet, path, query, nil)
}

func environmentPath(environmentID string) string {
	return "/environments/" + pathSegment(environmentID)
}
