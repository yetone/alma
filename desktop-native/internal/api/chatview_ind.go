package api

import (
	"context"
	"net/url"
)

// The chat view's indicators and banners above the composer: Plan Weave
// (GET /api/plan), the thread goal and loop (/api/threads/:id/goal|loop),
// 合成配方表 recipes (/api/refs/recipes) and project suggestions
// (/api/project-suggestions).

// CVIndTodo is one TodoWrite item (useThreadTodos' TodoItem).
type CVIndTodo struct {
	Content    string `json:"content"`
	ActiveForm string `json:"activeForm,omitempty"`
	Status     string `json:"status"` // pending | in_progress | completed
	UpdatedAt  string `json:"updatedAt,omitempty"`
}

// CVIndTodos fetches the thread's saved todo list (GET /api/todos?threadId=).
// The list outlives a restart in todos.json and is the only way back to it
// after the realtime todo_update broadcasts were missed.
func (c *Client) CVIndTodos(ctx context.Context, threadID string) ([]CVIndTodo, error) {
	var out struct {
		Todos []CVIndTodo `json:"todos"`
	}
	if err := c.do(ctx, "GET", "/api/todos?threadId="+url.QueryEscape(threadID), nil, &out); err != nil {
		return nil, err
	}
	return out.Todos, nil
}

// CVIndPlanBlock is planApiClient's PlanSnapshotBlock.
type CVIndPlanBlock struct {
	Ref             string `json:"ref"`
	ID              string `json:"id"`
	Type            string `json:"type"` // implementation | review
	Title           string `json:"title"`
	Status          string `json:"status"` // pending | ready | in_progress | done | blocked
	Runs            int    `json:"runs"`
	Cycles          int    `json:"cycles"`
	MaxReviewCycles int    `json:"maxReviewCycles,omitempty"`
	Outcome         string `json:"outcome,omitempty"` // passed | max_cycles
	BlockedReason   string `json:"blockedReason,omitempty"`
}

// CVIndPlanTask is PlanSnapshotTask.
type CVIndPlanTask struct {
	ID     string           `json:"id"`
	Title  string           `json:"title"`
	Status string           `json:"status"` // pending | ready | in_progress | done
	Deps   []string         `json:"deps"`
	Blocks []CVIndPlanBlock `json:"blocks"`
}

// CVIndPlan is PlanSnapshot.
type CVIndPlan struct {
	Exists        bool            `json:"exists"`
	WorkspacePath string          `json:"workspacePath"`
	OwnerThreadID string          `json:"ownerThreadId,omitempty"`
	Title         string          `json:"title,omitempty"`
	Goal          string          `json:"goal,omitempty"`
	Tasks         []CVIndPlanTask `json:"tasks"`
	Current       *struct {
		Kind string `json:"kind"` // block | feedback
		ID   string `json:"id"`
	} `json:"current"`
	OpenFeedback *struct {
		ID        string `json:"id"`
		SourceRef string `json:"sourceRef"`
		Content   string `json:"content"`
		Status    string `json:"status"`
	} `json:"openFeedback"`
	Progress struct {
		Done  int `json:"done"`
		Total int `json:"total"`
	} `json:"progress"`
}

// CVIndPlanUpdate is the plan_update broadcast (PlanUpdateBroadcast).
type CVIndPlanUpdate struct {
	ThreadID      string     `json:"threadId"`
	WorkspacePath string     `json:"workspacePath"`
	Snapshot      *CVIndPlan `json:"snapshot"`
}

// CVIndPlan fetches the thread's workspace plan.
func (c *Client) CVIndPlan(ctx context.Context, threadID string) (*CVIndPlan, error) {
	var out CVIndPlan
	if err := c.do(ctx, "GET", "/api/plan?threadId="+url.QueryEscape(threadID), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CVIndGoal is chatApiClient's ThreadGoal.
type CVIndGoal struct {
	Condition      string  `json:"condition"`
	PausedAt       float64 `json:"pausedAt,omitempty"`
	SetAt          float64 `json:"setAt"`
	TurnsEvaluated int     `json:"turnsEvaluated"`
	LastReason     string  `json:"lastReason,omitempty"`
	AchievedAt     float64 `json:"achievedAt,omitempty"`
}

// CVIndLoop is ThreadLoop.
type CVIndLoop struct {
	Prompt     string  `json:"prompt"`
	IntervalMs float64 `json:"intervalMs"`
	StartedAt  float64 `json:"startedAt"`
	Iterations int     `json:"iterations"`
	StoppedAt  float64 `json:"stoppedAt,omitempty"`
}

// CVIndGoal is GET /api/threads/:id/goal's goal (nil when none).
func (c *Client) CVIndGoal(ctx context.Context, threadID string) (*CVIndGoal, error) {
	var out struct {
		Goal *CVIndGoal `json:"goal"`
	}
	err := c.do(ctx, "GET", "/api/threads/"+url.PathEscape(threadID)+"/goal", nil, &out)
	return out.Goal, err
}

// CVIndLoop is GET /api/threads/:id/loop's loop (nil when none).
func (c *Client) CVIndLoop(ctx context.Context, threadID string) (*CVIndLoop, error) {
	var out struct {
		Loop *CVIndLoop `json:"loop"`
	}
	err := c.do(ctx, "GET", "/api/threads/"+url.PathEscape(threadID)+"/loop", nil, &out)
	return out.Loop, err
}

// CVIndGoalPaused is setThreadGoalPaused: pause keeps the goal and its
// history.
func (c *Client) CVIndGoalPaused(ctx context.Context, threadID string, paused bool) error {
	return c.do(ctx, "PUT", "/api/threads/"+url.PathEscape(threadID)+"/goal", map[string]any{"condition": "x", "paused": paused}, nil)
}

// CVIndGoalEdit is editThreadGoal: a new condition, in place.
func (c *Client) CVIndGoalEdit(ctx context.Context, threadID, condition string) error {
	return c.do(ctx, "PUT", "/api/threads/"+url.PathEscape(threadID)+"/goal", map[string]any{"condition": condition, "edit": true}, nil)
}

// CVIndGoalClear is clearThreadGoal.
func (c *Client) CVIndGoalClear(ctx context.Context, threadID string) error {
	return c.do(ctx, "DELETE", "/api/threads/"+url.PathEscape(threadID)+"/goal", nil, nil)
}

// CVIndLoopStop is stopThreadLoop.
func (c *Client) CVIndLoopStop(ctx context.Context, threadID string) error {
	return c.do(ctx, "DELETE", "/api/threads/"+url.PathEscape(threadID)+"/loop", nil, nil)
}

// CVBannerRecipe is referencesApiClient's ReadyRecipe.
type CVBannerRecipe struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Slots       []struct {
		Key    string `json:"key"`
		Label  string `json:"label"`
		Filled bool   `json:"filled"`
	} `json:"slots"`
	ExtractPrompt string `json:"extractPrompt"`
}

// CVBannerRecipes is getRecipes(threadId).open.
func (c *Client) CVBannerRecipes(ctx context.Context, threadID string) ([]CVBannerRecipe, error) {
	var out struct {
		Open []CVBannerRecipe `json:"open"`
	}
	err := c.do(ctx, "GET", "/api/refs/recipes?threadId="+url.QueryEscape(threadID), nil, &out)
	return out.Open, err
}

// CVBannerRecipeState is setRecipeState: dismissed | extracted.
func (c *Client) CVBannerRecipeState(ctx context.Context, threadID, recipeID, state string) error {
	return c.do(ctx, "POST", "/api/refs/recipes/state", map[string]any{"threadId": threadID, "recipeId": recipeID, "state": state}, nil)
}

// CVBannerSuggestion is threadBriefApiClient's ProjectSuggestion.
type CVBannerSuggestion struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"` // create | link
	WorkspaceID *string  `json:"workspaceId"`
	ThreadIDs   []string `json:"threadIds"`
	Draft       struct {
		Name    string `json:"name"`
		Brief   string `json:"brief"`
		Focus   string `json:"focus"`
		Threads []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
			Topic string `json:"topic"`
		} `json:"threads"`
		Conclusions   []string `json:"conclusions"`
		Location      string   `json:"location"`
		WorkspaceName string   `json:"workspaceName,omitempty"`
		Revisions     []struct {
			At       string `json:"at"`
			Feedback string `json:"feedback"`
		} `json:"revisions,omitempty"`
	} `json:"draft"`
	Reason string `json:"reason"`
	Status string `json:"status"`
}

// Has reports whether the suggestion includes the thread.
func (s *CVBannerSuggestion) Has(threadID string) bool {
	for _, id := range s.ThreadIDs {
		if id == threadID {
			return true
		}
	}
	return false
}

// CVBannerSuggestions is listSuggestions (the open ones).
func (c *Client) CVBannerSuggestions(ctx context.Context) ([]CVBannerSuggestion, error) {
	var out struct {
		Suggestions []CVBannerSuggestion `json:"suggestions"`
	}
	err := c.do(ctx, "GET", "/api/project-suggestions", nil, &out)
	return out.Suggestions, err
}

// CVBannerSuggestionDismiss is dismiss(id).
func (c *Client) CVBannerSuggestionDismiss(ctx context.Context, id string) error {
	return c.do(ctx, "POST", "/api/project-suggestions/"+url.PathEscape(id)+"/dismiss", nil, nil)
}

// CVBannerSuggestionRevise is revise(id, feedback): the AI redrafts the
// card from the user's own words.
func (c *Client) CVBannerSuggestionRevise(ctx context.Context, id, feedback string) (*CVBannerSuggestion, error) {
	var out CVBannerSuggestion
	if err := c.do(ctx, "POST", "/api/project-suggestions/"+url.PathEscape(id)+"/revise", map[string]any{"feedback": feedback}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CVBannerSuggestionEdits is accept's edits.
type CVBannerSuggestionEdits struct {
	Name      string   `json:"name"`
	Brief     string   `json:"brief"`
	Focus     string   `json:"focus"`
	Location  string   `json:"location"`
	ThreadIDs []string `json:"threadIds"`
}

// CVBannerSuggestionAccept is accept(id, edits): links the threads and
// creates the folder; never migrates files.
func (c *Client) CVBannerSuggestionAccept(ctx context.Context, id string, edits CVBannerSuggestionEdits) (string, error) {
	var out struct {
		WorkspaceID string `json:"workspaceId"`
	}
	err := c.do(ctx, "POST", "/api/project-suggestions/"+url.PathEscape(id)+"/accept", edits, &out)
	return out.WorkspaceID, err
}
