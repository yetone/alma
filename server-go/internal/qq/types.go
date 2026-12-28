// Package qq implements Alma's QQ Open Platform (QQ 开放平台) channel natively
// in Go, with zero third-party IM SDK dependencies.
//
// Structure:
//   - Contracts and settings: types.go, settings.go (value objects and ports).
//   - Gateway/protocol: token.go, api.go, gateway.go, stream.go, media.go,
//     ref.go, audio.go, qr.go.
//   - Bridge: bridge.go, mapping.go, ws.go, reply.go, interaction.go
//     (/ws/threads turn lifecycle, chanbind, slash commands, passive-window
//     fallback, and tool-artifact delivery).
//   - HTTP surface: routes.go (/api/qq/*, chatsend, CronSend).
package qq

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Platform is the channel's identifier in channel_mappings, chanbind, chatsend,
// cron delivery, and `alma send`.
const Platform = "qq"

// Group is the router kill-switch group name.
const Group = "qq"

// ChatScope distinguishes QQ private (C2C) and group chats.
type ChatScope string

const (
	ScopeC2C   ChatScope = "c2c"
	ScopeGroup ChatScope = "group"
)

// MsgType matches QQ Open Platform msg_type codes.
type MsgType int

const (
	MsgTypeText        MsgType = 0
	MsgTypeMarkdown    MsgType = 2
	MsgTypeArk         MsgType = 3
	MsgTypeEmbed       MsgType = 4
	MsgTypeInputNotify MsgType = 6
	MsgTypeMedia       MsgType = 7
)

// MediaFileType matches QQ Open Platform /files file_type codes.
type MediaFileType int

const (
	MediaImage MediaFileType = 1 // max 30 MB
	MediaVideo MediaFileType = 2 // max 100 MB
	MediaVoice MediaFileType = 3 // max 20 MB (SILK)
	MediaFile  MediaFileType = 4 // max 100 MB
)

// MaxUploadSize returns the QQ platform upload ceiling in bytes for t.
func MaxUploadSize(t MediaFileType) int64 {
	switch t {
	case MediaImage:
		return 30 * 1024 * 1024
	case MediaVoice:
		return 20 * 1024 * 1024
	case MediaVideo, MediaFile:
		return 100 * 1024 * 1024
	default:
		return 30 * 1024 * 1024
	}
}

// LargeFileThreshold is the size (>= 5 MB) at which uploads switch from base64
// /files to 4-step COS chunked upload.
const LargeFileThreshold = 5 * 1024 * 1024

// ReplyTarget identifies a peer and optional passive-reply anchor.
// MsgID wins over EventID when both are present (QQ requires mutual exclusion).
type ReplyTarget struct {
	Scope    ChatScope
	TargetID string // user_openid (c2c) or group_openid (group)
	MsgID    string // inbound message id (5-minute passive reply window)
	EventID  string // inbound interaction event id
}

// ChatID returns the canonical external_chat_id stored in channel_mappings
// ("c2c:<openid>" or "group:<openid>").
func (t ReplyTarget) ChatID() string {
	if t.TargetID == "" {
		return ""
	}
	return string(t.Scope) + ":" + t.TargetID
}

// Attachment is an inbound media attachment from QQ.
type Attachment struct {
	ContentType string `json:"content_type"`
	URL         string `json:"url"`
	Filename    string `json:"filename,omitempty"`
	Size        int64  `json:"size,omitempty"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
}

// InboundMessage is a normalized C2C or Group @ message from the QQ Gateway.
type InboundMessage struct {
	Scope       ChatScope
	SenderID    string
	SenderName  string
	GroupOpenID string
	MessageID   string
	Content     string
	Timestamp   time.Time
	Attachments []Attachment
	MsgIdx      string
	RefMsgIdx   string
	ReplyTarget ReplyTarget
}

// InteractionEvent represents a QQ INTERACTION_CREATE callback (e.g., inline button).
type InteractionEvent struct {
	ID          string
	OuterID     string
	Type        int // 11: inline keyboard, 12: callback command
	Scene       string
	UserOpenID  string
	GroupOpenID string
	ButtonID    string
	ButtonData  string
	ReplyTarget *ReplyTarget
}

// InlineButton is one button inside an InlineKeyboard row.
type InlineButton struct {
	ID         string             `json:"id,omitempty"`
	RenderData InlineButtonRender `json:"render_data"`
	Action     InlineButtonAction `json:"action"`
}

// InlineButtonRender describes how a button is drawn.
type InlineButtonRender struct {
	Label        string `json:"label"`
	VisitedLabel string `json:"visited_label,omitempty"`
	Style        int    `json:"style"` // 0: gray, 1: blue
}

// InlineButtonAction describes what happens when a button is clicked.
type InlineButtonAction struct {
	Type       int                    `json:"type"` // 1: callback, 2: command
	Permission InlineButtonPermission `json:"permission"`
	Data       string                 `json:"data"`
}

// InlineButtonPermission controls who can click a button.
type InlineButtonPermission struct {
	Type int `json:"type"` // 2: everyone
}

// InlineKeyboardRow holds buttons on one horizontal row.
type InlineKeyboardRow struct {
	Buttons []InlineButton `json:"buttons"`
}

// InlineKeyboard is the QQ inline keyboard payload attached to a message.
type InlineKeyboard struct {
	Content struct {
		Rows []InlineKeyboardRow `json:"rows"`
	} `json:"content"`
}

// SendOptions configures an outbound message request.
type SendOptions struct {
	Target   ReplyTarget
	MsgType  MsgType
	Content  string
	Markdown bool
	FileInfo string // for MsgTypeMedia
	Keyboard *InlineKeyboard
}

// MessageResponse is the subset of QQ OpenAPI send responses we consume.
type MessageResponse struct {
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	ExtInfo   struct {
		RefIdx string `json:"ref_idx,omitempty"`
	} `json:"ext_info,omitempty"`
}

// UploadResult is returned by /files or chunked upload completion.
type UploadResult struct {
	FileUUID string `json:"file_uuid"`
	FileInfo string `json:"file_info"`
	TTL      int    `json:"ttl"`
}

// StreamFrameRequest is one frame sent to POST /v2/users/{openid}/stream_messages.
type StreamFrameRequest struct {
	InputMode   string `json:"input_mode"`   // "replace"
	InputState  int    `json:"input_state"`  // 1 = generating, 10 = done
	ContentType string `json:"content_type"` // "markdown"
	ContentRaw  string `json:"content_raw"`
	EventID     string `json:"event_id"`
	MsgID       string `json:"msg_id"`
	MsgSeq      int    `json:"msg_seq"`
	Index       int    `json:"index"`
	StreamMsgID string `json:"stream_msg_id,omitempty"`
}

// APIError is returned when QQ OpenAPI responds with a non-2xx status or error payload.
type APIError struct {
	HTTPStatus int
	Path       string
	BizCode    int
	BizMessage string
}

func (e *APIError) Error() string {
	if e.BizCode != 0 {
		return fmt.Sprintf("QQ API %s: HTTP %d (code %d): %s", e.Path, e.HTTPStatus, e.BizCode, e.BizMessage)
	}
	return fmt.Sprintf("QQ API %s: HTTP %d: %s", e.Path, e.HTTPStatus, e.BizMessage)
}

// IsRateLimit reports whether the error is a QQ rate-limit response (429 / 50002).
func (e *APIError) IsRateLimit() bool {
	return e != nil && (e.HTTPStatus == 429 || e.BizCode == 50002)
}

// ErrUploadDailyLimitExceeded is returned when upload_prepare hits QQ's daily quota.
var ErrUploadDailyLimitExceeded = errors.New("qq: daily chunked upload quota exceeded")

// GatewayFatalError indicates a non-recoverable Gateway close (4914 sandbox/offline, 4915 banned).
type GatewayFatalError struct {
	CloseCode int
	Reason    string
}

func (e *GatewayFatalError) Error() string {
	return fmt.Sprintf("QQ Gateway fatal close %d: %s", e.CloseCode, e.Reason)
}

// PersistedSession holds Gateway resume state saved across restarts.
type PersistedSession struct {
	SessionID string `json:"session_id"`
	LastSeq   int64  `json:"last_seq"`
	SavedAt   int64  `json:"saved_at"`
}

// RefEntry stores summary metadata for a message indexed by msg_idx/ref_idx.
type RefEntry struct {
	Sender      string   `json:"sender"`
	Text        string   `json:"text"`
	Attachments []string `json:"attachments,omitempty"`
	Timestamp   int64    `json:"ts"`
}

// Ports / interfaces.

// TokenProvider manages QQ Open Platform OAuth2 app access tokens.
type TokenProvider interface {
	Token(ctx context.Context) (string, error)
	Invalidate()
}

// OpenAPIClient abstracts QQ Open Platform REST calls for testability.
type OpenAPIClient interface {
	GatewayURL(ctx context.Context) (string, error)
	SendMessage(ctx context.Context, opts SendOptions) (*MessageResponse, error)
	SendStreamFrame(ctx context.Context, openid string, frame StreamFrameRequest) (*MessageResponse, error)
	SendTyping(ctx context.Context, target ReplyTarget, seconds int) error
	AckInteraction(ctx context.Context, interactionID string, code int) error
	UploadMedia(ctx context.Context, target ReplyTarget, fileType MediaFileType, localPath string) (*UploadResult, error)
	Download(ctx context.Context, rawURL, dir, fileName string) (string, error)
}

// EventHandler receives events dispatched by an EventTransport.
type EventHandler struct {
	OnState       func(connected bool, err error)
	OnMessage     func(*InboundMessage)
	OnInteraction func(*InteractionEvent)
}

// EventTransport delivers inbound QQ events (default: WebSocket Gateway).
type EventTransport interface {
	Run(ctx context.Context, h EventHandler) error
}

// SessionStore persists Gateway session_id + last_seq for RESUME.
type SessionStore interface {
	Load() (*PersistedSession, error)
	Save(s *PersistedSession) error
	Clear() error
}

// UploadCache deduplicates media uploads by (scope, targetID, fileType, md5).
type UploadCache interface {
	Get(key string) (fileInfo string, ok bool)
	Set(key, fileInfo string, ttl time.Duration)
}

// RefStore indexes recent messages by msg_idx/ref_idx for quote resolution.
type RefStore interface {
	Record(idx string, entry RefEntry)
	Resolve(idx string) (RefEntry, bool)
}

// AudioTranscriber converts inbound QQ voice (SILK/AMR) to text.
type AudioTranscriber interface {
	Transcribe(ctx context.Context, filePath string) (string, error)
}

// StreamWriter controls a single C2C streaming reply session.
type StreamWriter interface {
	Update(fullText string)
	Complete(ctx context.Context) error
	Cancel()
}
