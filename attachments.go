package zoowork

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func conversationAttachmentPath(agentID, sessionID, attachmentID string) string {
	return agentPath(agentID) + "/conversations/" + pathSegment(sessionID) + "/attachments/" + pathSegment(attachmentID)
}

// GetConversationAttachmentURL returns a bearer download URL in the "url" field.
// Anyone holding the valid URL can read the file. Fetch it without the API key and keep
// it out of logs. On 409 attachment_stream_required, use ReadConversationAttachment or
// StreamConversationAttachment. See ReadConversationAttachment for selecting attachmentID.
func (c *Client) GetConversationAttachmentURL(ctx context.Context, agentID, sessionID, attachmentID string) (Object, error) {
	result, err := c.object(ctx, http.MethodGet, conversationAttachmentPath(agentID, sessionID, attachmentID)+"/download", nil, nil)
	if err != nil {
		return nil, err
	}
	if link, _ := result["url"].(string); link == "" {
		return nil, &Error{
			Status: http.StatusBadGateway, Type: "attachment_url_missing",
			Message: "attachment download response carries no url", Retryable: true,
		}
	}
	return result, nil
}

// ReadConversationAttachment reads an authorized attachment through the download URL when
// available and uses the authenticated content route on 409 attachment_stream_required.
//
// Pass the conversation_attachment_id from GetRunOutput. If it is absent, read files with
// an art_ ID through the Artifact library. Use an attachment.created event ID followed by
// ":0" only for event-derived attachments visible to the receiving Session. Events with a
// delivery intent of session_result or none are unavailable through the attachment routes.
func (c *Client) ReadConversationAttachment(ctx context.Context, agentID, sessionID, attachmentID string) ([]byte, error) {
	body, err := c.StreamConversationAttachment(ctx, agentID, sessionID, attachmentID)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return io.ReadAll(body)
}

// StreamConversationAttachment is like ReadConversationAttachment but returns the response body,
// so a large file does not have to fit in memory. The caller must close it.
func (c *Client) StreamConversationAttachment(ctx context.Context, agentID, sessionID, attachmentID string) (io.ReadCloser, error) {
	path := conversationAttachmentPath(agentID, sessionID, attachmentID)
	link, err := c.GetConversationAttachmentURL(ctx, agentID, sessionID, attachmentID)
	if err != nil {
		var apiError *Error
		if !errors.As(err, &apiError) || apiError.Status != http.StatusConflict || apiError.Type != "attachment_stream_required" {
			return nil, err
		}
		response, err := c.request(ctx, http.MethodGet, path+"/content", nil, nil, nil)
		if err != nil {
			return nil, err
		}
		return response.Body, nil
	}
	return c.storageBody(ctx, link["url"].(string))
}

// storageBody fetches the bearer URL without the API key.
func (c *Client) storageBody(ctx context.Context, target string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, &attachmentDownloadError{cause: redactAttachmentDownloadCause(err)}
	}
	response, err := c.storageClient.Do(req)
	if err != nil {
		return nil, &attachmentDownloadError{cause: redactAttachmentDownloadCause(err)}
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return response.Body, nil
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	return nil, responseError(response, raw)
}

func redactAttachmentDownloadCause(err error) error {
	if err == nil {
		return nil
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		// Keep the operation and sanitized cause without retaining the URL-bearing error.
		return &url.Error{Op: urlErr.Op, Err: redactAttachmentDownloadCause(urlErr.Err)}
	}
	// net/http embeds the raw Location in this untyped redirect error.
	if strings.HasPrefix(err.Error(), "failed to parse Location header ") {
		return errors.New("invalid attachment download redirect location")
	}
	return err
}

// attachmentDownloadError keeps credential-bearing URLs out of error messages while
// preserving the transport error for errors.Is and errors.As.
type attachmentDownloadError struct {
	cause error
}

func (e *attachmentDownloadError) Error() string {
	return "zoowork: attachment download request failed"
}

func (e *attachmentDownloadError) Unwrap() error { return e.cause }
