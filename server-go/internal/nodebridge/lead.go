package nodebridge

import (
	"context"
	"fmt"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// Lead is one host op of the Go lead service (G159): POST
// /__alma_go/lead-host, answered with Node's lambdas (leadTurn, a lead's
// report turn Go could not start itself). The answer is {result} or
// {error}.
func (c *Client) Lead(ctx context.Context, body any) (any, error) {
	if ctx.Err() != nil {
		return "failed", nil
	}
	v, err := c.call(ctx, "/__alma_go/lead-host", body)
	if err == errNoNode { // No request was sent.
		return "failed", nil
	}
	if err != nil {
		return nil, err
	}
	o, ok := jsonx.AsObject(v)
	if !ok {
		return nil, fmt.Errorf("nodebridge: lead-host: bad answer")
	}
	if e, ok := o.Val("error").(string); ok {
		return nil, fmt.Errorf("%s", e)
	}
	return o.Val("result"), nil
}
