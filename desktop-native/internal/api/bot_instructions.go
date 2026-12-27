package api

import (
	"context"
	"net/url"
)

type Instruction struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name"`
	Content string `json:"content"`
}

type InstructionRef struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

type InstructionLibrary struct {
	Items    []Instruction               `json:"items"`
	Bindings map[string][]InstructionRef `json:"bindings"`
}

const instructionsPath = "/api/bot-instructions"

func (c *Client) Instructions(ctx context.Context) (InstructionLibrary, error) {
	var out InstructionLibrary
	err := c.do(ctx, "GET", instructionsPath, nil, &out)
	return out, err
}

func (c *Client) SaveInstruction(ctx context.Context, item Instruction) (InstructionLibrary, error) {
	method, path := "POST", instructionsPath
	if item.ID != "" {
		method, path = "PUT", instructionsPath+"/"+url.PathEscape(item.ID)
	}
	var out InstructionLibrary
	err := c.do(ctx, method, path, item, &out)
	return out, err
}

func (c *Client) DeleteInstruction(ctx context.Context, id string) (InstructionLibrary, error) {
	var out InstructionLibrary
	err := c.do(ctx, "DELETE", instructionsPath+"/"+url.PathEscape(id), nil, &out)
	return out, err
}

func (c *Client) SetBotInstructions(ctx context.Context, botID string, refs []InstructionRef) (InstructionLibrary, error) {
	var out InstructionLibrary
	err := c.do(ctx, "PUT", "/api/bots/"+url.PathEscape(botID)+"/instructions", map[string]any{"bindings": refs}, &out)
	return out, err
}
