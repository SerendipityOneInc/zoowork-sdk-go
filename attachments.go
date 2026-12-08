package zoowork

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
)

// Conversation attachments are files the Agent delivered to a Session, such as deliver_files
// output and generated media. attachmentID is the attachment.created event ID followed by ":0",
// or the conversation_attachment_id of a GetRunOutput artifact. A Session-visibility delivery
// has a null artifact_id in run output, so the Artifact methods cannot read it.

func conversationAttachmentPath(agentID, sessionID, attachmentID string) string {
	return agentPath(agentID) + "/conversations/" + pathSegment(sessionID) + "/attachments/" + pathSegment(attachmentID)
}

// GetConversationAttachmentURL mints a short-lived download URL for one conversation attachment
// and returns {"url"}, for example to hand to a browser. The URL is a bearer credential: fetch it
// without the API key, and do not log it. There is no URL for a Session created with isolation
// "session", or for a file delivered only to its Session: the call returns a 409 *Error whose
// Type is attachment_stream_required. Use ReadConversationAttachment or
// StreamConversationAttachment there.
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

// ReadConversationAttachment reads one conversation attachment's bytes. It works for every
// attachment: it downloads through a short-lived URL, and where the server hands out no URL (a
// Session created with isolation "session", or a file delivered only to its Session), it reads
// the file through the API instead.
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

// storageBody fetches a signed URL WITHOUT the API key: the URL carries its own authorization,
// and the key must not leave for the storage host.
// Errors never carry the URL's query, which holds the signature.
func (c *Client) storageBody(ctx context.Context, target string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, errors.New("zoowork: attachment download URL is not a valid URL")
	}
	response, err := c.storageClient.Do(req)
	if err != nil {
		var urlError *url.Error
		if errors.As(err, &urlError) {
			return nil, &url.Error{Op: urlError.Op, URL: redactedURL(req.URL), Err: urlError.Err}
		}
		return nil, err
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return response.Body, nil
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	return nil, responseError(response, raw)
}

func redactedURL(u *url.URL) string {
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}
