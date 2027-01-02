package ai

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"log"
	"runtime/debug"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/ai/providerutils"
)

// CallSettings are the language model call settings shared by
// generateText and streamText.
type CallSettings struct {
	MaxOutputTokens  *int
	Temperature      *float64
	TopP             *float64
	TopK             *float64
	PresencePenalty  *float64
	FrequencyPenalty *float64
	StopSequences    []string
	Seed             *int
	Reasoning        string
}

// Include selects optional data recorded in step results.
type Include struct {
	RequestBody     bool
	RequestMessages bool
	RawChunks       bool
}

// PrepareStepOptions is passed to PrepareStep.
type PrepareStepOptions struct {
	Model               provider.LanguageModel
	Steps               []*StepResult
	StepNumber          int
	Instructions        *Instructions
	InitialInstructions *Instructions
	Messages            []ModelMessage
	InitialMessages     []ModelMessage
	ResponseMessages    []ModelMessage
}

// PrepareStepResult overrides settings for one step (nil fields keep the
// defaults).
type PrepareStepResult struct {
	Model           provider.LanguageModel
	ToolChoice      *ToolChoice
	ActiveTools     []string
	ToolOrder       []string
	Instructions    *Instructions
	System          *Instructions
	Messages        []ModelMessage
	Headers         map[string]string
	ProviderOptions provider.ProviderOptions
}

// PrepareStepFunc is prepareStep.
type PrepareStepFunc func(PrepareStepOptions) (*PrepareStepResult, error)

// Internal holds test hooks (_internal).
type Internal struct {
	GenerateID     func() string
	GenerateCallID func() string
	Now            func() time.Time
	// RetrySleep replaces the retry delay.
	RetrySleep func(ctx context.Context, d time.Duration) error
}

// StreamTextOptions are the streamText options.
type StreamTextOptions struct {
	Model provider.LanguageModel
	PromptOptions
	CallSettings

	Tools       *ToolSet
	ToolChoice  *ToolChoice
	ActiveTools []string
	ToolOrder   []string

	MaxRetries      *int
	Headers         map[string]string
	ProviderOptions provider.ProviderOptions

	// StopWhen defaults to IsStepCount(1).
	StopWhen       []StopCondition
	PrepareStep    PrepareStepFunc
	RepairToolCall RepairToolCallFunc
	Download       DownloadFunc
	// DeferToolCalls, when set and returning skip=true for a tool call at
	// model-call-end, skips executing that client tool call and emits a
	// synthetic tool-result with output so tool-call/tool-result pairs stay
	// balanced and StopWhen can end the step right away (e.g. pending mid-turn
	// steering).
	DeferToolCalls func(toolName string) (skip bool, output any)

	IncludeRawChunks bool
	Include          Include

	OnChunk      func(StreamPart)
	OnRetry      func(RetryEvent)
	OnError      func(err any)
	OnStepFinish func(*StepResult)
	OnFinish     func(*EndEvent)
	OnAbort      func(AbortEvent)

	Internal Internal
}

// partBuffer is a broadcast buffer: every reader sees all parts from the
// beginning.
type partBuffer struct {
	mu     sync.Mutex
	cond   *sync.Cond
	parts  []StreamPart
	closed bool
}

func newPartBuffer() *partBuffer {
	b := &partBuffer{}
	b.cond = sync.NewCond(&b.mu)
	return b
}

func (b *partBuffer) push(p StreamPart) {
	b.mu.Lock()
	b.parts = append(b.parts, p)
	b.mu.Unlock()
	b.cond.Broadcast()
}

func (b *partBuffer) close() {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.cond.Broadcast()
}

func (b *partBuffer) all() iter.Seq[StreamPart] {
	return func(yield func(StreamPart) bool) {
		i := 0
		for {
			b.mu.Lock()
			for i >= len(b.parts) && !b.closed {
				b.cond.Wait()
			}
			if i >= len(b.parts) {
				b.mu.Unlock()
				return
			}
			p := b.parts[i]
			i++
			b.mu.Unlock()
			if !yield(p) {
				return
			}
		}
	}
}

// StreamTextResult is the result of StreamText. The call runs eagerly in
// a background goroutine; every stream accessor replays from the start.
type StreamTextResult struct {
	ctx       context.Context
	opts      StreamTextOptions
	model     provider.LanguageModel
	stepModel provider.LanguageModel
	callID    string
	now       func() time.Time
	genID     func() string

	out  *partBuffer
	done chan struct{}

	// producer state
	closed bool

	// output transform state
	firstTextID string
	textPM      provider.ProviderMetadata

	// event processor state
	content          []StreamPart
	activeText       map[string]int
	textGrowers      map[int]*textGrower
	activeReasoning  map[string]int
	recordedRequest  RequestMetadata
	recordedWarnings []provider.Warning
	noOutputErr      error
	steps            []*StepResult
	totalUsage       *Usage
	finishReason     string
	rawFinishReason  string
	currentStepMsgs  []ModelMessage
	nextStepMsgs     []ModelMessage
	hasNextStepMsgs  bool
	requestMsgs      []ModelMessage
	initialMessages  []ModelMessage
	initialResponse  []ModelMessage
	initialInstr     *Instructions
	instructionsNext *Instructions
	stopConditions   []StopCondition
	maxRetries       int
	err              error
	end              *EndEvent
}

// StreamText mirrors streamText.
func StreamText(ctx context.Context, opts StreamTextOptions) *StreamTextResult {
	if ctx == nil {
		ctx = context.Background()
	}
	r := &StreamTextResult{ctx: ctx, opts: opts, model: opts.Model, out: newPartBuffer(), done: make(chan struct{})}
	r.now = opts.Internal.Now
	if r.now == nil {
		r.now = time.Now
	}
	r.genID = opts.Internal.GenerateID
	if r.genID == nil {
		r.genID = providerutils.CreateIDGenerator("aitxt", 24)
	}
	genCall := opts.Internal.GenerateCallID
	if genCall == nil {
		genCall = providerutils.CreateIDGenerator("call", 24)
	}
	r.callID = genCall()
	r.stopConditions = opts.StopWhen
	if len(r.stopConditions) == 0 {
		r.stopConditions = []StopCondition{IsStepCount(1)}
	}
	if opts.IncludeRawChunks {
		r.opts.Include.RawChunks = true
	}
	r.maxRetries = 2
	if opts.MaxRetries != nil {
		r.maxRetries = *opts.MaxRetries
	}
	go r.run()
	return r
}

// FullStream iterates over all stream parts.
func (r *StreamTextResult) FullStream() iter.Seq[StreamPart] { return r.out.all() }

// Stream is result.stream (the full stream).
func (r *StreamTextResult) Stream() iter.Seq[StreamPart] { return r.out.all() }

// TextStream iterates over the text deltas.
func (r *StreamTextResult) TextStream() iter.Seq[string] {
	return func(yield func(string) bool) {
		for p := range r.out.all() {
			if p.Type == "text-delta" && !yield(p.Text) {
				return
			}
		}
	}
}

// Wait blocks until the call has finished (consumeStream).
func (r *StreamTextResult) Wait() { <-r.done }

// Err is the rejection reason of the result promises (nil on success).
func (r *StreamTextResult) Err() error { r.Wait(); return r.err }

// Steps returns the recorded steps.
func (r *StreamTextResult) Steps() ([]*StepResult, error) {
	r.Wait()
	return r.steps, r.err
}

// Text returns the final step's text.
func (r *StreamTextResult) Text() (string, error) {
	r.Wait()
	if r.err != nil {
		return "", r.err
	}
	return r.steps[len(r.steps)-1].Text(), nil
}

// FinishReason returns the final finish reason.
func (r *StreamTextResult) FinishReason() (string, error) {
	r.Wait()
	return r.finishReason, r.err
}

// TotalUsage returns the usage summed over steps.
func (r *StreamTextResult) TotalUsage() (Usage, error) {
	r.Wait()
	if r.totalUsage == nil {
		return Usage{}, r.err
	}
	return *r.totalUsage, r.err
}

// Response returns the final step's response metadata (with messages of
// all steps).
func (r *StreamTextResult) Response() (*ResponseMetadata, error) {
	r.Wait()
	if r.err != nil {
		return nil, r.err
	}
	resp := r.steps[len(r.steps)-1].Response
	resp.Messages = r.end.ResponseMessages
	resp.hasMsgs = true
	return &resp, nil
}

// End returns the onEnd event (nil if no step finished).
func (r *StreamTextResult) End() *EndEvent { r.Wait(); return r.end }

func (r *StreamTextResult) abortReason() error {
	cause := context.Cause(r.ctx)
	switch {
	case cause == nil:
		return nil
	case errors.Is(cause, context.DeadlineExceeded):
		return provider.NewError("TimeoutError", "The operation was aborted due to timeout", nil)
	case errors.Is(cause, context.Canceled):
		return &AbortError{}
	}
	return cause
}

// emit is the outer stream pull: abort check, then the output transform
// and event processor.
func (r *StreamTextResult) emit(p StreamPart) bool {
	if r.closed {
		return false
	}
	if r.ctx.Err() != nil {
		reason := r.abortReason()
		if r.opts.OnAbort != nil {
			r.opts.OnAbort(AbortEvent{CallID: r.callID, Steps: r.steps, Reason: reason})
		}
		ap := StreamPart{Type: "abort"}
		if reason != nil {
			s := provider.GetErrorMessage(reason)
			ap.Reason = &s
		}
		r.outputTransform(ap)
		r.closeStream()
		return false
	}
	r.outputTransform(p)
	return true
}

func (r *StreamTextResult) closeStream() {
	if r.closed {
		return
	}
	r.closed = true
	defer r.out.close()
	r.flush()
}

func (r *StreamTextResult) outputTransform(p StreamPart) {
	if p.Type != "text-delta" && p.Type != "text-start" && p.Type != "text-end" {
		r.process(p)
		return
	}
	if r.firstTextID == "" {
		r.firstTextID = p.ID
	} else if p.ID != r.firstTextID {
		r.process(p)
		return
	}
	if p.Type != "text-delta" {
		r.process(p)
		return
	}
	if p.ProviderMetadata != nil {
		r.textPM = p.ProviderMetadata
	}
	if p.Text == "" {
		return
	}
	r.process(StreamPart{Type: "text-delta", ID: r.firstTextID, Text: p.Text, ProviderMetadata: r.textPM})
}

// process is the event processor.
func (r *StreamTextResult) process(p StreamPart) {
	// An error is the caller's before the stream's readers see it: they turn
	// it into text, and whoever kept that text first would keep it in place
	// of the error itself (postmortem/882).
	if p.Type == "error" {
		if err, ok := p.Error.(error); ok && provider.IsErrorNamed(err, "AI_NoOutputGeneratedError") {
			r.noOutputErr = err
		}
		if r.opts.OnError != nil {
			r.opts.OnError(p.Error)
		}
	}
	r.out.push(p)
	if r.opts.OnChunk != nil {
		r.opts.OnChunk(p)
	}
	switch p.Type {
	case "custom", "source", "tool-call", "tool-approval-request", "tool-approval-response", "tool-error":
		r.content = append(r.content, p)
	case "text-start", "reasoning-start":
		typ := "text"
		m := r.activeText
		if p.Type == "reasoning-start" {
			typ, m = "reasoning", r.activeReasoning
		}
		r.content = append(r.content, StreamPart{Type: typ, ProviderMetadata: p.ProviderMetadata})
		m[p.ID] = len(r.content) - 1
	case "text-delta", "reasoning-delta", "text-end", "reasoning-end":
		m, kind := r.activeText, "text"
		if p.Type == "reasoning-delta" || p.Type == "reasoning-end" {
			m, kind = r.activeReasoning, "reasoning"
		}
		idx, ok := m[p.ID]
		if !ok {
			r.out.push(StreamPart{Type: "error", Error: fmt.Sprintf("%s part %s not found", kind, p.ID)})
			return
		}
		c := &r.content[idx]
		c.Text = growText(&r.textGrowers, idx, c.Text, p.Text)
		if p.ProviderMetadata != nil {
			c.ProviderMetadata = p.ProviderMetadata
		}
		if p.Type == "text-end" || p.Type == "reasoning-end" {
			delete(m, p.ID)
		}
	case "file", "reasoning-file":
		r.content = append(r.content, StreamPart{Type: p.Type, File: p.File, ProviderMetadata: p.ProviderMetadata})
	case "tool-result":
		if !p.Preliminary {
			r.content = append(r.content, p)
		}
	case "start-step":
		r.content = nil
		r.textGrowers = nil
		r.activeText = map[string]int{}
		r.activeReasoning = map[string]int{}
		if p.Request != nil {
			r.recordedRequest = *p.Request
		}
		r.recordedWarnings = p.Warnings
	case "finish-step":
		msgs, err := toResponseMessages(r.content, r.opts.Tools)
		if err != nil {
			r.out.push(StreamPart{Type: "error", Error: err})
			return
		}
		req := r.recordedRequest
		req.Messages = nil
		if r.opts.Include.RequestMessages {
			req.Messages = cloneMessages(r.requestMsgs)
		}
		resp := ResponseMetadata{}
		if p.Response != nil {
			resp = *p.Response
		}
		resp.Messages = msgs
		resp.hasMsgs = true
		stepModel := r.stepModel
		if stepModel == nil {
			stepModel = r.model
		}
		var sm StepModel
		if stepModel != nil {
			sm = StepModel{Provider: stepModel.Provider(), ModelID: stepModel.ModelID()}
		}
		step := &StepResult{CallID: r.callID, StepNumber: len(r.steps),
			Model:   sm,
			Content: r.content, FinishReason: p.FinishReason, RawFinishReason: p.RawFinishReason,
			Performance: p.Performance, Warnings: r.recordedWarnings, Request: req, Response: resp,
			ProviderMetadata: p.ProviderMetadata}
		if p.Usage != nil {
			step.Usage = *p.Usage
		}
		if r.opts.OnStepFinish != nil {
			r.opts.OnStepFinish(step)
		}
		r.steps = append(r.steps, step)
		r.nextStepMsgs = append(append([]ModelMessage{}, r.currentStepMsgs...), msgs...)
		r.hasNextStepMsgs = true
	case "finish":
		r.totalUsage = p.TotalUsage
		r.finishReason = p.FinishReason
		r.rawFinishReason = p.RawFinishReason
	}
}

func cloneMessages(m []ModelMessage) []ModelMessage {
	if m == nil {
		return nil
	}
	return append([]ModelMessage{}, m...)
}

// flush is the event processor flush.
func (r *StreamTextResult) flush() {
	if len(r.steps) == 0 || r.noOutputErr != nil {
		switch {
		case r.ctx.Err() != nil:
			r.err = r.abortReason()
		case r.noOutputErr != nil:
			r.err = r.noOutputErr
		default:
			r.err = NoOutputGeneratedError("No output generated. Check the stream for errors.", nil)
		}
		return
	}
	if r.finishReason == "" {
		r.finishReason = "other"
	}
	if r.totalUsage == nil {
		r.totalUsage = &Usage{}
	}
	final := r.steps[len(r.steps)-1]
	ev := &EndEvent{CallID: r.callID, StepNumber: final.StepNumber, Model: final.Model,
		FinishReason: final.FinishReason, RawFinishReason: final.RawFinishReason,
		Usage: *r.totalUsage, TotalUsage: *r.totalUsage, Text: final.Text(), ReasoningText: final.ReasoningText(), Reasoning: final.Reasoning(),
		Request: final.Request, Response: final.Response, ProviderMetadata: final.ProviderMetadata,
		Steps: r.steps, FinalStep: final}
	ev.ResponseMessages = append(ev.ResponseMessages, r.initialResponse...)
	for _, s := range r.steps {
		ev.Content = append(ev.Content, s.Content...)
		ev.Files = append(ev.Files, s.Files()...)
		ev.Sources = append(ev.Sources, s.Sources()...)
		ev.ToolCalls = append(ev.ToolCalls, s.ToolCalls()...)
		ev.ToolResults = append(ev.ToolResults, s.ToolResults()...)
		ev.ResponseMessages = append(ev.ResponseMessages, s.Response.Messages...)
		ev.Warnings = append(ev.Warnings, s.Warnings...)
	}
	r.end = ev
	if r.opts.OnFinish != nil {
		r.opts.OnFinish(ev)
	}
}

func (r *StreamTextResult) run() {
	defer close(r.done)
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[ai.StreamText] recovered panic: %v\n%s", rec, debug.Stack())
			panicErr := fmt.Errorf("streamText panic: %v", rec)
			if !r.closed {
				func() {
					defer func() { _ = recover() }()
					r.emit(StreamPart{Type: "error", Error: panicErr})
				}()
				func() {
					defer func() { _ = recover() }()
					r.closeStream()
				}()
				if !r.closed {
					r.closed = true
					r.out.close()
				}
			}
			if r.err == nil || len(r.steps) == 0 {
				r.err = panicErr
			}
		}
	}()
	r.process(StreamPart{Type: "start"})
	sp, err := StandardizePrompt(r.opts.PromptOptions)
	if err == nil {
		r.initialMessages = sp.Messages
		r.initialInstr = sp.Instructions
		r.instructionsNext = sp.Instructions
		err = r.streamStep(0, Usage{})
	}
	if err != nil {
		r.emit(StreamPart{Type: "error", Error: err})
	}
	r.closeStream()
}

func (r *StreamTextResult) callSettings() provider.CallOptions {
	s := r.opts.CallSettings
	return provider.CallOptions{MaxOutputTokens: s.MaxOutputTokens, Temperature: s.Temperature, TopP: s.TopP, TopK: s.TopK,
		PresencePenalty: s.PresencePenalty, FrequencyPenalty: s.FrequencyPenalty, StopSequences: s.StopSequences,
		Seed: s.Seed, Reasoning: s.Reasoning, Headers: r.opts.Headers}
}

// streamStep runs one step; a returned error is emitted by the caller.
func (r *StreamTextResult) streamStep(currentStep int, usage Usage) error {
	var prevResp []ModelMessage
	for _, s := range r.steps {
		prevResp = append(prevResp, s.Response.Messages...)
	}
	accumulated := append(append([]ModelMessage{}, r.initialResponse...), prevResp...)
	stepInput := r.nextStepMsgs
	if !r.hasNextStepMsgs {
		stepInput = append(append([]ModelMessage{}, r.initialMessages...), r.initialResponse...)
	}
	var ps *PrepareStepResult
	if r.opts.PrepareStep != nil {
		var err error
		ps, err = r.opts.PrepareStep(PrepareStepOptions{Model: r.model, Steps: r.steps, StepNumber: len(r.steps),
			Instructions: r.instructionsNext, InitialInstructions: r.initialInstr, Messages: stepInput,
			InitialMessages: r.initialMessages, ResponseMessages: accumulated})
		if err != nil {
			return err
		}
	}
	if ps == nil {
		ps = &PrepareStepResult{}
	}
	stepModel := r.model
	if ps.Model != nil {
		stepModel = ps.Model
	}
	r.stepModel = stepModel
	activeTools := r.opts.ActiveTools
	if ps.ActiveTools != nil {
		activeTools = ps.ActiveTools
	}
	stepTools := filterActiveTools(r.opts.Tools, activeTools)
	toolOrder := r.opts.ToolOrder
	if ps.ToolOrder != nil {
		toolOrder = ps.ToolOrder
	}
	toolChoice := r.opts.ToolChoice
	if ps.ToolChoice != nil {
		toolChoice = ps.ToolChoice
	}
	stepMessages := stepInput
	if ps.Messages != nil {
		stepMessages = ps.Messages
	}
	r.currentStepMsgs = stepMessages
	stepInstr := r.instructionsNext
	if ps.Instructions != nil {
		stepInstr = ps.Instructions
	} else if ps.System != nil {
		stepInstr = ps.System
	}
	r.instructionsNext = stepInstr
	stepHeaders := r.opts.Headers
	if ps.Headers != nil {
		stepHeaders = ps.Headers
	}
	providerOptions := mergeProviderOptions(r.opts.ProviderOptions, ps.ProviderOptions)
	stepStart := r.now()

	call, err := Retry(r.ctx, RetrySettings{MaxRetries: r.maxRetries, Sleep: r.opts.Internal.RetrySleep, OnRetry: r.opts.OnRetry},
		func() (*modelCall, error) {
			return r.streamLanguageModelCall(stepModel, stepTools, toolOrder, toolChoice, stepInstr, stepMessages, stepHeaders, providerOptions)
		})
	if err != nil {
		return err
	}

	stepRequest := &RequestMetadata{}
	if r.opts.Include.RequestBody && call.request != nil {
		stepRequest.Body = call.request.Body
	}
	if r.opts.Include.RequestMessages {
		stepRequest.Messages = cloneMessages(stepMessages)
	}
	r.requestMsgs = stepRequest.Messages

	stepModelID := ""
	if stepModel != nil {
		stepModelID = stepModel.ModelID()
	}

	var (
		stepToolCalls     []StreamPart
		stepToolOutputs   []StreamPart
		stepApprovalResps []StreamPart
		warnings          []provider.Warning
		finishReason      = "other"
		rawFinishReason   string
		gotTerminal       bool
		gotOutput         bool
		stepUsage         Usage
		stepPM            provider.ProviderMetadata
		firstChunk        = true
		perf              Performance
		toolExecMs        = map[string]float64{}
		stepResp          = ResponseMetadata{ID: r.genID(), Timestamp: r.now(), ModelID: stepModelID}
	)

	stepTransform := func(c StreamPart) {
		if c.Type == "model-call-start" {
			warnings = c.Warnings
			return
		}
		if firstChunk {
			firstChunk = false
			w := warnings
			if w == nil {
				w = []provider.Warning{}
			}
			r.emit(StreamPart{Type: "start-step", Request: stepRequest, Warnings: w})
		}
		if isOutputChunkType(c.Type) {
			gotOutput = true
		}
		switch c.Type {
		case "file", "custom", "source", "text-start", "text-end", "reasoning-start", "reasoning-end",
			"reasoning-delta", "reasoning-file", "tool-input-start", "tool-input-end", "tool-input-delta",
			"tool-approval-request":
			r.emit(c)
		case "text-delta":
			if c.Text != "" {
				r.emit(c)
			}
		case "tool-call":
			r.emit(c)
			stepToolCalls = append(stepToolCalls, c)
		case "tool-approval-response":
			r.emit(c)
			stepApprovalResps = append(stepApprovalResps, c)
		case "tool-result":
			r.emit(c)
			if !c.Preliminary {
				stepToolOutputs = append(stepToolOutputs, c)
			}
		case "tool-error":
			r.emit(c)
			stepToolOutputs = append(stepToolOutputs, c)
		case "tool-execution-end":
			toolExecMs[c.ToolCallID] = c.toolExecMs
		case "model-call-response-metadata":
			if c.ID != "" {
				stepResp.ID = c.ID
			}
			if c.timestamp != nil {
				stepResp.Timestamp = *c.timestamp
			}
			if c.modelID != "" {
				stepResp.ModelID = c.modelID
			}
		case "model-call-end":
			gotTerminal = true
			if c.Usage != nil {
				stepUsage = *c.Usage
			}
			finishReason = c.FinishReason
			rawFinishReason = c.RawFinishReason
			stepPM = c.ProviderMetadata
			if c.Performance != nil {
				perf = *c.Performance
			}
		case "error":
			gotTerminal = true
			r.emit(c)
			finishReason = "error"
		case "raw":
			if r.opts.Include.RawChunks {
				r.emit(c)
			}
		}
	}

	// invokeToolCallbacksFromStream + executeToolsFromStream
	ongoing := map[string]string{}
	var toExecute []StreamPart
	toolOpts := func(id string) ToolExecutionOptions {
		return ToolExecutionOptions{ToolCallID: id, Messages: stepMessages, Ctx: r.ctx}
	}
	handle := func(c StreamPart) {
		stepTransform(c)
		if tools := r.opts.Tools; tools != nil {
			switch c.Type {
			case "tool-input-start":
				ongoing[c.ID] = c.ToolName
				if t := tools.Get(c.ToolName); t != nil && t.OnInputStart != nil {
					t.OnInputStart(toolOpts(c.ID))
				}
			case "tool-input-delta":
				if t := tools.Get(ongoing[c.ID]); t != nil && t.OnInputDelta != nil {
					t.OnInputDelta(c.Delta, toolOpts(c.ID))
				}
			case "tool-call":
				name, ok := ongoing[c.ToolCallID]
				delete(ongoing, c.ToolCallID)
				if t := tools.Get(name); ok && t != nil && t.OnInputAvailable != nil {
					t.OnInputAvailable(c.Input, toolOpts(c.ToolCallID))
				}
			}
		}
		switch c.Type {
		case "tool-call":
			if c.Invalid {
				return
			}
			t := r.opts.Tools.Get(c.ToolName)
			if t != nil && t.Execute != nil && !provider.IsTrue(c.ProviderExecuted) {
				toExecute = append(toExecute, c)
			}
		case "model-call-end":
			calls := toExecute
			toExecute = nil
			if len(calls) == 0 || r.closed {
				return
			}
			var runCalls []StreamPart
			if r.opts.DeferToolCalls != nil {
				for _, tc := range calls {
					if skip, output := r.opts.DeferToolCalls(tc.ToolName); skip {
						stepTransform(StreamPart{
							Type:             "tool-result",
							ToolCallID:       tc.ToolCallID,
							ToolName:         tc.ToolName,
							Input:            tc.Input,
							Output:           output,
							Dynamic:          tc.Dynamic,
							Title:            tc.Title,
							ProviderMetadata: tc.ProviderMetadata,
							ToolMetadata:     tc.ToolMetadata,
						})
					} else {
						runCalls = append(runCalls, tc)
					}
				}
				if len(runCalls) == 0 {
					return
				}
				calls = runCalls
			}
			results := make(chan []StreamPart, len(calls))
			for _, tc := range calls {
				go func(tc StreamPart) {
					results <- r.executeToolCall(tc, stepMessages)
				}(tc)
			}
			for range calls {
				for _, p := range <-results {
					stepTransform(p)
				}
			}
		}
	}
	for c := range call.stream {
		handle(c)
		if r.closed {
			return nil
		}
	}
	if r.closed {
		return nil
	}

	// step flush
	if !gotTerminal && !gotOutput {
		r.emit(StreamPart{Type: "error", Error: NoOutputGeneratedError("No output generated. The model stream ended without a finish chunk.", nil)})
		r.closeStream()
		return nil
	}
	perf.StepTimeMs = float64(r.now().Sub(stepStart).Microseconds()) / 1000
	perf.ToolExecutionMs = toolExecMs
	resp := stepResp
	if call.response != nil {
		resp.Headers = call.response.Headers
	}
	su := stepUsage
	r.emit(StreamPart{Type: "finish-step", FinishReason: finishReason, RawFinishReason: rawFinishReason, Usage: &su,
		Performance: &perf, ProviderMetadata: stepPM, Response: &resp})
	combined := AddUsage(usage, stepUsage)
	if r.closed {
		return nil
	}
	answered := make(map[string]bool, len(stepToolOutputs)+len(stepApprovalResps))
	clientOutputs, denied := 0, 0
	for _, o := range stepToolOutputs {
		if !provider.IsTrue(o.ProviderExecuted) {
			clientOutputs++
			answered[o.ToolCallID] = true
		}
	}
	for _, a := range stepApprovalResps {
		if a.Approved != nil && !*a.Approved {
			denied++
			if a.ToolCall != nil {
				answered[a.ToolCall.ToolCallID] = true
			}
		}
	}
	clientCalls := 0
	allClientAnswered := true
	for _, c := range stepToolCalls {
		if !provider.IsTrue(c.ProviderExecuted) {
			clientCalls++
			if !answered[c.ToolCallID] {
				allClientAnswered = false
			}
		}
	}
	if clientCalls > 0 && allClientAnswered && clientCalls == clientOutputs+denied && !isStopConditionMet(r.stopConditions, r.steps) {
		if err := r.streamStep(currentStep+1, combined); err != nil {
			r.emit(StreamPart{Type: "error", Error: err})
			r.closeStream()
		}
		return nil
	}
	r.emit(StreamPart{Type: "finish", FinishReason: finishReason, RawFinishReason: rawFinishReason, TotalUsage: &combined})
	r.closeStream()
	return nil
}

func isOutputChunkType(t string) bool {
	switch t {
	case "file", "custom", "source", "text-start", "text-end", "text-delta", "reasoning-start", "reasoning-end",
		"reasoning-delta", "reasoning-file", "tool-input-start", "tool-input-end", "tool-input-delta",
		"tool-approval-request", "tool-approval-response", "tool-call", "tool-result", "tool-error":
		return true
	}
	return false
}

// executeToolCall runs one tool and returns tool-execution-end plus the
// tool output part.
func (r *StreamTextResult) executeToolCall(tc StreamPart, messages []ModelMessage) []StreamPart {
	p, ms := executeToolCall(r.ctx, r.opts.Tools, tc, messages)
	return []StreamPart{{Type: "tool-execution-end", ToolCallID: tc.ToolCallID, toolExecMs: ms}, p}
}

// executeToolCall mirrors executeToolCall: it returns the tool-result or
// tool-error part and the execution time in ms.
func executeToolCall(ctx context.Context, tools *ToolSet, tc StreamPart, messages []ModelMessage) (StreamPart, float64) {
	t := tools.Get(tc.ToolName)
	start := time.Now()
	out, err := safeExecute(t, tc, ToolExecutionOptions{ToolCallID: tc.ToolCallID, Messages: messages, Ctx: ctx})
	ms := float64(time.Since(start).Microseconds()) / 1000
	if err != nil {
		return StreamPart{Type: "tool-error", ToolCallID: tc.ToolCallID, ToolName: tc.ToolName, Input: tc.Input, Error: err,
			Dynamic: provider.Bool(t.IsDynamic()), ProviderMetadata: tc.ProviderMetadata, ToolMetadata: tc.ToolMetadata}, ms
	}
	return StreamPart{Type: "tool-result", ToolCallID: tc.ToolCallID, ToolName: tc.ToolName, Input: tc.Input, Output: out,
		Dynamic: provider.Bool(t.IsDynamic()), ProviderMetadata: tc.ProviderMetadata, ToolMetadata: tc.ToolMetadata}, ms
}

func safeExecute(t *Tool, tc StreamPart, opts ToolExecutionOptions) (out any, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("%v", rec)
		}
	}()
	return t.Execute(tc.Input, opts)
}

type modelCall struct {
	stream   iter.Seq[StreamPart]
	request  *provider.RequestInfo
	response *provider.ResponseInfo
}

// streamLanguageModelCall mirrors streamLanguageModelCall.
func (r *StreamTextResult) streamLanguageModelCall(model provider.LanguageModel, tools *ToolSet, toolOrder []string,
	toolChoice *ToolChoice, instructions *Instructions, messages []ModelMessage, headers map[string]string, providerOptions provider.ProviderOptions) (*modelCall, error) {
	if model == nil {
		return nil, fmt.Errorf("streamText: nil language model")
	}
	sp, err := StandardizePrompt(PromptOptions{Instructions: instructions, Messages: messages,
		AllowSystemInMessages: r.opts.AllowSystemInMessages})
	if err != nil {
		return nil, err
	}
	prompt, err := ConvertToLanguageModelPrompt(r.ctx, sp, model.SupportedURLs(r.ctx), r.opts.Download)
	if err != nil {
		return nil, err
	}
	co := r.callSettings()
	co.Headers = headers
	co.Prompt = prompt
	co.Tools = prepareTools(tools, toolOrder)
	co.ToolChoice = prepareToolChoice(toolChoice)
	co.ProviderOptions = providerOptions
	co.IncludeRawChunks = r.opts.Include.RawChunks
	callStart := r.now()
	res, err := model.DoStream(r.ctx, co)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, fmt.Errorf("streamText: nil stream result")
	}
	return &modelCall{request: res.Request, response: res.Response,
		stream: languageModelStreamParts(r.ctx, res.Stream, tools, r.opts.RepairToolCall, sp.Instructions, sp.Messages, r.now, callStart)}, nil
}

// languageModelStreamParts maps provider stream parts onto ai stream parts.
func languageModelStreamParts(ctx context.Context, in iter.Seq[provider.StreamPart], tools *ToolSet, repair RepairToolCallFunc,
	instructions *Instructions, messages []ModelMessage, now func() time.Time, callStart time.Time) iter.Seq[StreamPart] {
	return func(yield func(StreamPart) bool) {
		toolCalls := map[string]StreamPart{}
		var ttfo *float64
		var peak peakSpeedTracker
		for c := range in {
			isDelta := (c.Type == "text-delta" || c.Type == "reasoning-delta" || c.Type == "tool-input-delta") && c.Delta != ""
			if c.Type == "tool-call" || c.Type == "file" || c.Type == "reasoning-file" || isDelta {
				ms := float64(now().Sub(callStart).Microseconds()) / 1000
				if ttfo == nil {
					v := ms
					ttfo = &v
				}
				if isDelta {
					peak.Add(ms, c.Delta)
				}
			}
			var outs []StreamPart
			switch c.Type {
			case "text-start", "text-end", "reasoning-start", "reasoning-end":
				outs = append(outs, StreamPart{Type: c.Type, ID: c.ID, ProviderMetadata: c.ProviderMetadata})
			case "text-delta", "reasoning-delta":
				outs = append(outs, StreamPart{Type: c.Type, ID: c.ID, Text: c.Delta, ProviderMetadata: c.ProviderMetadata})
			case "file", "reasoning-file":
				f := &GeneratedFile{MediaType: c.MediaType}
				if c.Data != nil {
					if c.Data.Type == "url" {
						f.Base64 = c.Data.URL
					} else {
						f.Base64 = c.Data.Data
					}
				}
				outs = append(outs, StreamPart{Type: c.Type, File: f, ProviderMetadata: c.ProviderMetadata})
			case "finish":
				u := Usage{}
				if c.Usage != nil {
					u = AsUsage(*c.Usage)
				}
				ms := float64(now().Sub(callStart).Microseconds()) / 1000
				perf := &Performance{ResponseTimeMs: ms, TimeToFirstOutputMs: ttfo,
					EffectiveOutputTokensPerSecond: tokensPerSecond(u.OutputTokens, ms),
					PeakOutputTokensPerSecond:      peak.Peak(u.OutputTokens, DecodeWindowMs(ms, ttfo))}
				p := StreamPart{Type: "model-call-end", Usage: &u, ProviderMetadata: c.ProviderMetadata, Performance: perf}
				if c.FinishReason != nil {
					p.FinishReason = c.FinishReason.Unified
					p.RawFinishReason = c.FinishReason.Raw
				}
				outs = append(outs, p)
			case "tool-call":
				tc := parseToolCall(ctx, c, tools, repair, instructions, messages)
				toolCalls[tc.ToolCallID] = tc
				outs = append(outs, tc)
				if tc.Invalid && !provider.IsTrue(tc.ProviderExecuted) {
					outs = append(outs, StreamPart{Type: "tool-error", ToolCallID: tc.ToolCallID, ToolName: tc.ToolName,
						Input: tc.Input, Error: provider.GetErrorMessage(tc.Error), Dynamic: provider.Bool(true),
						Title: tc.Title, ToolMetadata: tc.ToolMetadata})
				}
			case "tool-approval-request":
				tc, ok := toolCalls[c.ToolCallID]
				if !ok {
					outs = append(outs, StreamPart{Type: "error", Error: provider.NewError("AI_ToolCallNotFoundForApprovalError",
						fmt.Sprintf("Tool call \"%s\" not found for approval request \"%s\".", c.ToolCallID, c.ApprovalID), nil)})
					break
				}
				outs = append(outs, StreamPart{Type: "tool-approval-request", ApprovalID: c.ApprovalID, ToolCall: &tc})
			case "tool-result":
				tc, ok := toolCalls[c.ToolCallID]
				p := StreamPart{ToolCallID: c.ToolCallID, ToolName: c.ToolName, ProviderExecuted: provider.Bool(true),
					Dynamic: c.Dynamic, ProviderMetadata: c.ProviderMetadata}
				if ok {
					p.Input = tc.Input
					p.ToolMetadata = tc.ToolMetadata
				}
				if provider.IsTrue(c.IsError) {
					p.Type, p.Error = "tool-error", c.Result
				} else {
					p.Type, p.Output = "tool-result", c.Result
				}
				outs = append(outs, p)
			case "tool-input-start":
				t := tools.Get(c.ToolName)
				dyn := c.Dynamic
				if dyn == nil {
					dyn = provider.Bool(t.IsDynamic())
				}
				p := StreamPart{Type: c.Type, ID: c.ID, ToolName: c.ToolName, ProviderMetadata: c.ProviderMetadata,
					ProviderExecuted: c.ProviderExecuted, Dynamic: dyn}
				if t != nil {
					p.Title = t.Title
					p.ToolMetadata = t.Metadata
				}
				outs = append(outs, p)
			case "tool-input-delta":
				outs = append(outs, StreamPart{Type: c.Type, ID: c.ID, Delta: c.Delta, ProviderMetadata: c.ProviderMetadata})
			case "tool-input-end":
				outs = append(outs, StreamPart{Type: c.Type, ID: c.ID, ProviderMetadata: c.ProviderMetadata})
			case "stream-start":
				w := c.Warnings
				if w == nil {
					w = []provider.Warning{}
				}
				outs = append(outs, StreamPart{Type: "model-call-start", Warnings: w})
			case "response-metadata":
				outs = append(outs, StreamPart{Type: "model-call-response-metadata", ID: c.ID, timestamp: c.Timestamp, modelID: c.ModelID})
			case "source":
				outs = append(outs, StreamPart{Type: "source", SourceType: c.SourceType, ID: c.ID, URL: c.URL, Title: c.Title,
					MediaType: c.MediaType, Filename: c.Filename, ProviderMetadata: c.ProviderMetadata})
			case "custom":
				outs = append(outs, StreamPart{Type: "custom", Kind: c.Kind, ProviderMetadata: c.ProviderMetadata})
			case "error":
				outs = append(outs, StreamPart{Type: "error", Error: c.Error})
			case "raw":
				outs = append(outs, StreamPart{Type: "raw", RawValue: c.RawValue})
			}
			for _, o := range outs {
				if !yield(o) {
					return
				}
			}
		}
	}
}

func tokensPerSecond(tokens *int, ms float64) float64 {
	if tokens == nil || ms <= 0 {
		return 0
	}
	return float64(*tokens) / (ms / 1000)
}
