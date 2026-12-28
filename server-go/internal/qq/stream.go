package qq

import (
	"context"
	"errors"
	"sync"
	"time"
)

const (
	streamInputModeReplace    = "replace"
	streamInputStateGenerate  = 1
	streamInputStateDone      = 10
	streamContentTypeMarkdown = "markdown"
	streamMaxRetries          = 3
	streamRetryBaseDelay      = time.Second
)

// StreamSession implements StreamWriter for QQ C2C stream_messages.
// Each Update takes the full accumulated text so far (input_mode=replace) and
// flushes at most once per throttle window (>= 300ms) with a fixed msg_seq and
// monotonically increasing index.
type StreamSession struct {
	api      OpenAPIClient
	openid   string
	msgID    string
	eventID  string
	throttle time.Duration
	logf     func(string, ...any)

	mu        sync.Mutex
	streamID  string
	msgSeq    int
	index     int
	lastFlush time.Time
	pending   string
	lastSent  string
	timer     *time.Timer
	inFlight  bool
	doneCh    chan struct{}
	completed bool
}

// NewStreamSession creates a throttled C2C stream writer anchored to msgID.
func NewStreamSession(api OpenAPIClient, openid, msgID string, throttle time.Duration, logf func(string, ...any)) *StreamSession {
	if throttle < minStreamThrottleMS*time.Millisecond {
		throttle = defaultStreamThrottleMS * time.Millisecond
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &StreamSession{
		api:      api,
		openid:   openid,
		msgID:    msgID,
		eventID:  msgID,
		throttle: throttle,
		logf:     logf,
		msgSeq:   nextMsgSeq(time.Now()),
	}
}

func (s *StreamSession) Update(fullText string) {
	if fullText == "" {
		return
	}
	s.mu.Lock()
	if s.completed {
		s.mu.Unlock()
		return
	}
	s.pending = fullText
	if s.inFlight {
		s.mu.Unlock()
		return
	}
	elapsed := time.Since(s.lastFlush)
	if s.lastFlush.IsZero() || elapsed >= s.throttle {
		if s.timer != nil {
			s.timer.Stop()
			s.timer = nil
		}
		s.startFlushLocked(streamInputStateGenerate)
		s.mu.Unlock()
		return
	}
	if s.timer == nil {
		wait := s.throttle - elapsed
		s.timer = time.AfterFunc(wait, func() {
			s.mu.Lock()
			s.timer = nil
			if !s.completed && !s.inFlight && s.pending != s.lastSent {
				s.startFlushLocked(streamInputStateGenerate)
			}
			s.mu.Unlock()
		})
	}
	s.mu.Unlock()
}

func (s *StreamSession) Complete(ctx context.Context) error {
	s.mu.Lock()
	if s.completed {
		s.mu.Unlock()
		return nil
	}
	s.completed = true
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	ch := s.doneCh
	inFlight := s.inFlight
	s.mu.Unlock()

	if inFlight && ch != nil {
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	s.mu.Lock()
	text := s.pending
	if text == "" {
		text = s.lastSent
	}
	if text == "" {
		s.mu.Unlock()
		return nil
	}
	frame := s.nextFrameLocked(text, streamInputStateDone)
	s.mu.Unlock()

	_, err := s.sendWithRetry(ctx, frame)
	return err
}

func (s *StreamSession) Cancel() {
	s.mu.Lock()
	s.completed = true
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.mu.Unlock()
}

func (s *StreamSession) startFlushLocked(state int) {
	text := s.pending
	if text == "" || text == s.lastSent {
		return
	}
	s.inFlight = true
	ch := make(chan struct{})
	s.doneCh = ch
	frame := s.nextFrameLocked(text, state)

	go func() {
		defer func() {
			s.mu.Lock()
			s.inFlight = false
			close(ch)
			// If more text arrived while flushing, schedule a trailing flush.
			if !s.completed && s.pending != s.lastSent && s.timer == nil {
				wait := s.throttle
				s.timer = time.AfterFunc(wait, func() {
					s.mu.Lock()
					s.timer = nil
					if !s.completed && !s.inFlight && s.pending != s.lastSent {
						s.startFlushLocked(streamInputStateGenerate)
					}
					s.mu.Unlock()
				})
			}
			s.mu.Unlock()
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		resp, err := s.sendWithRetry(ctx, frame)
		s.mu.Lock()
		s.lastFlush = time.Now()
		if err != nil {
			s.logf("[QQ] stream flush error: %v", err)
		} else {
			s.lastSent = frame.ContentRaw
			if resp != nil && resp.ID != "" && s.streamID == "" {
				s.streamID = resp.ID
			}
		}
		s.mu.Unlock()
	}()
}

func (s *StreamSession) nextFrameLocked(text string, state int) StreamFrameRequest {
	idx := s.index
	s.index++
	return StreamFrameRequest{
		InputMode:   streamInputModeReplace,
		InputState:  state,
		ContentType: streamContentTypeMarkdown,
		ContentRaw:  text,
		EventID:     s.eventID,
		MsgID:       s.msgID,
		MsgSeq:      s.msgSeq,
		Index:       idx,
		StreamMsgID: s.streamID,
	}
}

func (s *StreamSession) sendWithRetry(ctx context.Context, frame StreamFrameRequest) (*MessageResponse, error) {
	var lastErr error
	for attempt := 0; attempt <= streamMaxRetries; attempt++ {
		resp, err := s.api.SendStreamFrame(ctx, s.openid, frame)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		var apiErr *APIError
		if !errors.As(err, &apiErr) || !apiErr.IsRateLimit() || attempt == streamMaxRetries {
			return nil, err
		}
		delay := streamRetryBaseDelay << attempt
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		case <-t.C:
		}
	}
	return nil, lastErr
}
