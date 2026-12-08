package main

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/multica-ai/multica/server/internal/cli"
)

const mcpProjectListDefaultLimit = 50

type mcpProjectListInput struct {
	Search string `json:"search,omitempty" jsonschema:"Filter by text in the project title"`
	Status string `json:"status,omitempty" jsonschema:"Comma-separated project statuses (e.g. planned,in_progress)"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Page size, 1-200 (default 50)"`
	Offset int    `json:"offset,omitempty" jsonschema:"Number of projects to skip"`
}

type mcpAgentListInput struct {
	IncludeArchived bool `json:"include_archived,omitempty" jsonschema:"Include archived agents"`
}

type mcpMemberListInput struct{}

func registerMCPLookupTools(server *mcp.Server, client *cli.APIClient) {
	addMCPTool(server, client, readOnlyMCPTool("project_list",
		"List projects in the workspace. Returns projects, total, and has_more."), mcpProjectList)
	addMCPTool(server, client, readOnlyMCPTool("agent_list",
		"List agents in the workspace, for use as issue assignees."), mcpAgentList)
	addMCPTool(server, client, readOnlyMCPTool("member_list",
		"List workspace members, for use as issue assignees."), mcpMemberList)
}

func mcpProjectList(ctx context.Context, client *cli.APIClient, in mcpProjectListInput) (map[string]any, error) {
	limit := in.Limit
	if limit == 0 {
		limit = mcpProjectListDefaultLimit
	}
	if limit < 1 || limit > projectListMaxPageSize {
		return nil, fmt.Errorf("limit must be between 1 and %d", projectListMaxPageSize)
	}
	if in.Offset < 0 {
		return nil, fmt.Errorf("offset must be 0 or more")
	}
	params := url.Values{}
	params.Set("workspace_id", client.WorkspaceID)
	if in.Search != "" {
		params.Set("q", in.Search)
	}
	if in.Status != "" {
		params.Set("status", in.Status)
	}
	params.Set("limit", strconv.Itoa(limit))
	if in.Offset > 0 {
		params.Set("offset", strconv.Itoa(in.Offset))
	}
	var result map[string]any
	if err := client.GetJSON(ctx, "/api/projects?"+params.Encode(), &result); err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	return result, nil
}

func mcpAgentList(ctx context.Context, client *cli.APIClient, in mcpAgentListInput) (map[string]any, error) {
	params := url.Values{}
	params.Set("workspace_id", client.WorkspaceID)
	if in.IncludeArchived {
		params.Set("include_archived", "true")
	}
	var agents []map[string]any
	if err := client.GetJSON(ctx, "/api/agents?"+params.Encode(), &agents); err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	if agents == nil {
		agents = []map[string]any{}
	}
	return map[string]any{"agents": agents}, nil
}

func mcpMemberList(ctx context.Context, client *cli.APIClient, _ mcpMemberListInput) (map[string]any, error) {
	var members []map[string]any
	if err := client.GetJSON(ctx, "/api/workspaces/"+url.PathEscape(client.WorkspaceID)+"/members", &members); err != nil {
		return nil, fmt.Errorf("list members: %w", err)
	}
	if members == nil {
		members = []map[string]any{}
	}
	return map[string]any{"members": members}, nil
}
