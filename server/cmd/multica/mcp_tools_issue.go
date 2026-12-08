package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/multica-ai/multica/server/internal/cli"
	"github.com/multica-ai/multica/server/internal/fieldlimit"
)

// mcpIssueListDefaultLimit keeps an unbounded list call small enough for a
// model's context; callers page with offset.
const mcpIssueListDefaultLimit = 50

type mcpIssueGetInput struct {
	Issue             string `json:"issue" jsonschema:"Issue key (e.g. MUL-123) or full UUID"`
	ResolveProperties bool   `json:"resolve_properties,omitempty" jsonschema:"Replace custom property IDs and values with their names"`
}

type mcpIssueListInput struct {
	Status   string `json:"status,omitempty" jsonschema:"Filter by status key (e.g. todo, in_progress, done)"`
	Priority string `json:"priority,omitempty" jsonschema:"Filter by priority: urgent, high, medium, low, none"`
	Assignee string `json:"assignee,omitempty" jsonschema:"Filter by assignee: member, agent, or squad name, email, or UUID"`
	Project  string `json:"project,omitempty" jsonschema:"Filter by project ID (UUID or unique prefix from project_list)"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Page size, 1-100 (default 50)"`
	Offset   int    `json:"offset,omitempty" jsonschema:"Number of issues to skip"`
}

type mcpIssueSearchInput struct {
	Query         string `json:"query" jsonschema:"Text to search for in issue titles, descriptions, and comments"`
	Limit         int    `json:"limit,omitempty" jsonschema:"Maximum number of results (default 20)"`
	IncludeClosed bool   `json:"include_closed,omitempty" jsonschema:"Include done and cancelled issues"`
	Project       string `json:"project,omitempty" jsonschema:"Restrict to a project ID (UUID or unique prefix from project_list)"`
}

type mcpIssueCommentListInput struct {
	Issue     string `json:"issue" jsonschema:"Issue key (e.g. MUL-123) or full UUID"`
	Thread    string `json:"thread,omitempty" jsonschema:"Return only this thread: the root comment ID"`
	Recent    int    `json:"recent,omitempty" jsonschema:"Return only the N most recent threads"`
	Since     string `json:"since,omitempty" jsonschema:"Return only comments created after this RFC3339 timestamp"`
	RootsOnly bool   `json:"roots_only,omitempty" jsonschema:"Return thread roots without replies"`
	Full      bool   `json:"full,omitempty" jsonschema:"Return resolved threads in full instead of root plus conclusion"`
}

type mcpIssueRunListInput struct {
	Issue  string `json:"issue" jsonschema:"Issue key (e.g. MUL-123) or full UUID"`
	Active bool   `json:"active,omitempty" jsonschema:"Return only runs that are still in flight"`
}

type mcpIssueRunMessagesInput struct {
	Run   string `json:"run" jsonschema:"Run ID: full UUID, or a short prefix together with issue"`
	Issue string `json:"issue,omitempty" jsonschema:"Issue the run belongs to; required for a short run prefix"`
	Since int    `json:"since,omitempty" jsonschema:"Return only messages after this sequence number"`
}

type mcpIssueCreateInput struct {
	Title       string `json:"title" jsonschema:"Issue title"`
	Description string `json:"description,omitempty" jsonschema:"Issue description in Markdown"`
	Status      string `json:"status,omitempty" jsonschema:"Initial status key (default: the workspace default)"`
	Priority    string `json:"priority,omitempty" jsonschema:"Priority: urgent, high, medium, low, none"`
	Project     string `json:"project,omitempty" jsonschema:"Project ID (UUID or unique prefix from project_list)"`
	Assignee    string `json:"assignee,omitempty" jsonschema:"Member, agent, or squad name, email, or UUID. Assigning an agent starts a run."`
	Parent      string `json:"parent,omitempty" jsonschema:"Parent issue key or UUID, to create a sub-issue"`
}

type mcpIssueUpdateInput struct {
	Issue       string  `json:"issue" jsonschema:"Issue key (e.g. MUL-123) or full UUID"`
	Title       *string `json:"title,omitempty" jsonschema:"New title"`
	Description *string `json:"description,omitempty" jsonschema:"New description in Markdown; replaces the whole description"`
	Priority    *string `json:"priority,omitempty" jsonschema:"Priority: urgent, high, medium, low, none"`
	Project     *string `json:"project,omitempty" jsonschema:"Project ID (UUID or unique prefix from project_list); empty string removes the issue from its project"`
	StartDate   *string `json:"start_date,omitempty" jsonschema:"Start date (YYYY-MM-DD); empty string clears it"`
	DueDate     *string `json:"due_date,omitempty" jsonschema:"Due date (YYYY-MM-DD); empty string clears it"`
}

type mcpIssueSetStatusInput struct {
	Issue  string `json:"issue" jsonschema:"Issue key (e.g. MUL-123) or full UUID"`
	Status string `json:"status" jsonschema:"Status key (e.g. todo, in_progress, in_review, done, cancelled)"`
}

type mcpIssueAssignInput struct {
	Issue    string `json:"issue" jsonschema:"Issue key (e.g. MUL-123) or full UUID"`
	Assignee string `json:"assignee,omitempty" jsonschema:"Member, agent, or squad name, email, or UUID. Assigning an agent starts a run."`
	Unassign bool   `json:"unassign,omitempty" jsonschema:"Remove the current assignee instead"`
}

type mcpIssueCommentAddInput struct {
	Issue    string `json:"issue" jsonschema:"Issue key (e.g. MUL-123) or full UUID"`
	Content  string `json:"content" jsonschema:"Comment text in Markdown"`
	ParentID string `json:"parent_id,omitempty" jsonschema:"Comment ID to reply to"`
}

func registerMCPIssueTools(server *mcp.Server, client *cli.APIClient) {
	addMCPTool(server, client, readOnlyMCPTool("issue_get",
		"Get one issue by key (MUL-123) or UUID."), mcpIssueGet)
	addMCPTool(server, client, readOnlyMCPTool("issue_list",
		"List issues in the workspace with optional filters. Returns issues, total, limit, offset, and has_more."), mcpIssueList)
	addMCPTool(server, client, readOnlyMCPTool("issue_search",
		"Search issues by text."), mcpIssueSearch)
	addMCPTool(server, client, readOnlyMCPTool("issue_comment_list",
		"List an issue's comments."), mcpIssueCommentList)
	addMCPTool(server, client, readOnlyMCPTool("issue_run_list",
		"List an issue's agent runs."), mcpIssueRunList)
	addMCPTool(server, client, readOnlyMCPTool("issue_run_messages",
		"List the messages (output and tool calls) of one agent run."), mcpIssueRunMessages)

	addMCPTool(server, client, writeMCPTool("issue_create",
		"Create an issue. Returns the created issue, including its key.", false), mcpIssueCreate)
	addMCPTool(server, client, writeMCPTool("issue_update",
		"Change an issue's title, description, priority, project, or dates. Only the fields given are changed.", false), mcpIssueUpdate)
	addMCPTool(server, client, writeMCPTool("issue_set_status",
		"Set an issue's status.", true), mcpIssueSetStatus)
	addMCPTool(server, client, writeMCPTool("issue_assign",
		"Assign an issue to a member, agent, or squad, or unassign it.", true), mcpIssueAssign)
	addMCPTool(server, client, writeMCPTool("issue_comment_add",
		"Add a comment to an issue. Returns the comment, including its ID.", false), mcpIssueCommentAdd)
}

func mcpIssueGet(ctx context.Context, client *cli.APIClient, in mcpIssueGetInput) (map[string]any, error) {
	issueRef, err := resolveIssueRef(ctx, client, in.Issue)
	if err != nil {
		return nil, fmt.Errorf("resolve issue: %w", err)
	}
	var issue map[string]any
	if err := client.GetJSON(ctx, "/api/issues/"+url.PathEscape(issueRef.ID), &issue); err != nil {
		return nil, fmt.Errorf("get issue: %w", err)
	}
	if in.ResolveProperties {
		if err := resolveIssueProperties(ctx, client, nil, &memberDirectory{}, []any{issue}); err != nil {
			return nil, err
		}
	}
	return issue, nil
}

func mcpIssueList(ctx context.Context, client *cli.APIClient, in mcpIssueListInput) (map[string]any, error) {
	limit := in.Limit
	if limit == 0 {
		limit = mcpIssueListDefaultLimit
	}
	if limit < 1 || limit > issueListMaxPageSize {
		return nil, fmt.Errorf("limit must be between 1 and %d; use offset to page through more", issueListMaxPageSize)
	}
	if in.Offset < 0 {
		return nil, fmt.Errorf("offset must be zero or greater")
	}

	params := url.Values{}
	params.Set("workspace_id", client.WorkspaceID)
	if in.Status != "" {
		params.Set("status", in.Status)
	}
	if in.Priority != "" {
		params.Set("priority", in.Priority)
	}
	params.Set("limit", strconv.Itoa(limit))
	if in.Offset > 0 {
		params.Set("offset", strconv.Itoa(in.Offset))
	}
	if in.Assignee != "" {
		_, assigneeID, err := resolveAssignee(ctx, client, in.Assignee, issueAssigneeKinds)
		if err != nil {
			return nil, fmt.Errorf("resolve assignee: %w", err)
		}
		params.Set("assignee_id", assigneeID)
	}
	if in.Project != "" {
		project, err := resolveProjectID(ctx, client, in.Project)
		if err != nil {
			return nil, err
		}
		params.Set("project_id", project.ID)
	}

	var result map[string]any
	if err := client.GetJSON(ctx, "/api/issues?"+params.Encode(), &result); err != nil {
		return nil, fmt.Errorf("list issues: %w", err)
	}
	issues, _ := result["issues"].([]any)
	if issues == nil {
		issues = []any{}
	}
	total, _ := result["total"].(float64)
	hasMore, _ := issueListPageInfo(result, in.Offset, limit)
	return map[string]any{
		"issues":   issues,
		"total":    int(total),
		"limit":    limit,
		"offset":   in.Offset,
		"has_more": hasMore,
	}, nil
}

func mcpIssueSearch(ctx context.Context, client *cli.APIClient, in mcpIssueSearchInput) (map[string]any, error) {
	if strings.TrimSpace(in.Query) == "" {
		return nil, errors.New("query is required")
	}
	params := url.Values{}
	params.Set("q", in.Query)
	limit := in.Limit
	if limit <= 0 {
		limit = 20
	}
	params.Set("limit", strconv.Itoa(limit))
	if in.IncludeClosed {
		params.Set("include_closed", "true")
	}
	if in.Project != "" {
		project, err := resolveProjectID(ctx, client, in.Project)
		if err != nil {
			return nil, err
		}
		params.Set("project_id", project.ID)
	}
	var result map[string]any
	if err := client.GetJSON(ctx, "/api/issues/search?"+params.Encode(), &result); err != nil {
		return nil, fmt.Errorf("search issues: %w", err)
	}
	return result, nil
}

func mcpIssueCommentList(ctx context.Context, client *cli.APIClient, in mcpIssueCommentListInput) (map[string]any, error) {
	if in.Recent < 0 {
		return nil, errors.New("recent must be a positive integer")
	}
	issueRef, err := resolveIssueRef(ctx, client, in.Issue)
	if err != nil {
		return nil, fmt.Errorf("resolve issue: %w", err)
	}
	params := url.Values{}
	if in.Since != "" {
		params.Set("since", in.Since)
	}
	if in.RootsOnly {
		params.Set("roots_only", "true")
	}
	// Same folding rule as `multica issue comment list`: the server folds
	// resolved threads only on complete-thread reads.
	if !in.RootsOnly && in.Since == "" && !in.Full {
		params.Set("fold", "true")
	}
	if in.Thread != "" {
		params.Set("thread", in.Thread)
	}
	if in.Recent > 0 {
		params.Set("recent", strconv.Itoa(in.Recent))
	}
	path := "/api/issues/" + url.PathEscape(issueRef.ID) + "/comments"
	if len(params) > 0 {
		path += "?" + params.Encode()
	}
	var comments []map[string]any
	if err := client.GetJSON(ctx, path, &comments); err != nil {
		return nil, fmt.Errorf("list comments: %w", err)
	}
	if comments == nil {
		comments = []map[string]any{}
	}
	return map[string]any{"comments": comments}, nil
}

func mcpIssueRunList(ctx context.Context, client *cli.APIClient, in mcpIssueRunListInput) (map[string]any, error) {
	issueRef, err := resolveIssueRef(ctx, client, in.Issue)
	if err != nil {
		return nil, fmt.Errorf("resolve issue: %w", err)
	}
	path := "/api/issues/" + url.PathEscape(issueRef.ID) + "/task-runs"
	if in.Active {
		path += "?active=true"
	}
	var runs []map[string]any
	headers, err := client.GetJSONWithHeaders(ctx, path, &runs)
	if err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	if runs == nil {
		runs = []map[string]any{}
	}
	return map[string]any{
		"runs": runs,
		// A truncated active-run read looks complete in the body; absence of
		// a run cannot be concluded from it.
		"truncated": headers.Get(headerActiveRunsTruncated) == "true",
	}, nil
}

func mcpIssueRunMessages(ctx context.Context, client *cli.APIClient, in mcpIssueRunMessagesInput) (map[string]any, error) {
	issueID := ""
	if in.Issue != "" {
		issueRef, err := resolveIssueRef(ctx, client, in.Issue)
		if err != nil {
			return nil, fmt.Errorf("resolve issue: %w", err)
		}
		issueID = issueRef.ID
	}
	taskRef, err := resolveTaskRunID(ctx, client, issueID, in.Run)
	if err != nil {
		return nil, fmt.Errorf("resolve run: %w", err)
	}
	path := "/api/tasks/" + url.PathEscape(taskRef.ID) + "/messages"
	if in.Since > 0 {
		path += "?since=" + strconv.Itoa(in.Since)
	}
	var messages []map[string]any
	if err := client.GetJSON(ctx, path, &messages); err != nil {
		return nil, fmt.Errorf("list run messages: %w", err)
	}
	if messages == nil {
		messages = []map[string]any{}
	}
	return map[string]any{"messages": messages}, nil
}

func mcpIssueCreate(ctx context.Context, client *cli.APIClient, in mcpIssueCreateInput) (map[string]any, error) {
	if strings.TrimSpace(in.Title) == "" {
		return nil, errors.New("title is required")
	}
	if in.Status != "" {
		if err := validateIssueStatus(in.Status); err != nil {
			return nil, err
		}
	}
	if in.Priority != "" {
		if err := validateIssuePriority(in.Priority); err != nil {
			return nil, err
		}
	}

	body := map[string]any{"title": in.Title}
	if in.Description != "" {
		body["description"] = in.Description
	}
	if in.Status != "" {
		body["status"] = in.Status
	}
	if in.Priority != "" {
		body["priority"] = in.Priority
	}
	if in.Parent != "" {
		parent, err := resolveIssueRef(ctx, client, in.Parent)
		if err != nil {
			return nil, fmt.Errorf("resolve parent issue: %w", err)
		}
		body["parent_issue_id"] = parent.ID
	}
	if in.Project != "" {
		resolveProject := resolveProjectIDForNewWork
		if in.Parent != "" {
			// A sub-issue may stay in its parent's archived project; the server checks that.
			resolveProject = resolveProjectID
		}
		project, err := resolveProject(ctx, client, in.Project)
		if err != nil {
			return nil, fmt.Errorf("resolve project: %w", err)
		}
		body["project_id"] = project.ID
	}
	if in.Assignee != "" {
		assigneeType, assigneeID, err := resolveAssignee(ctx, client, in.Assignee, issueAssigneeKinds)
		if err != nil {
			return nil, fmt.Errorf("resolve assignee: %w", err)
		}
		body["assignee_type"] = assigneeType
		body["assignee_id"] = assigneeID
	}

	var result map[string]any
	if err := client.PostJSON(ctx, "/api/issues", body, &result); err != nil {
		if msg, ok := activeDuplicateIssueCreateMessage(err); ok {
			return nil, errors.New(msg)
		}
		return nil, fmt.Errorf("create issue: %w", err)
	}
	return result, nil
}

func mcpIssueUpdate(ctx context.Context, client *cli.APIClient, in mcpIssueUpdateInput) (map[string]any, error) {
	if in.Priority != nil {
		if err := validateIssuePriority(*in.Priority); err != nil {
			return nil, err
		}
	}
	body := map[string]any{}
	if in.Title != nil {
		if strings.TrimSpace(*in.Title) == "" {
			return nil, errors.New("title cannot be empty")
		}
		body["title"] = *in.Title
	}
	if in.Description != nil {
		body["description"] = *in.Description
	}
	if in.Priority != nil {
		body["priority"] = *in.Priority
	}
	if in.StartDate != nil {
		body["start_date"] = *in.StartDate
	}
	if in.DueDate != nil {
		body["due_date"] = *in.DueDate
	}
	if in.Project == nil && len(body) == 0 {
		return nil, errors.New("no fields to update; pass title, description, priority, project, start_date, or due_date")
	}

	issueRef, err := resolveIssueRef(ctx, client, in.Issue)
	if err != nil {
		return nil, fmt.Errorf("resolve issue: %w", err)
	}
	if in.Project != nil {
		if *in.Project == "" {
			body["project_id"] = nil
		} else {
			// Naming the issue's current archived project is an ordinary edit;
			// the server refuses only a move into one.
			project, err := resolveProjectID(ctx, client, *in.Project)
			if err != nil {
				return nil, fmt.Errorf("resolve project: %w", err)
			}
			body["project_id"] = project.ID
		}
	}

	var result map[string]any
	if err := client.PutJSON(ctx, "/api/issues/"+url.PathEscape(issueRef.ID), body, &result); err != nil {
		return nil, issueDescriptionWriteError("update issue", err)
	}
	return result, nil
}

func mcpIssueSetStatus(ctx context.Context, client *cli.APIClient, in mcpIssueSetStatusInput) (map[string]any, error) {
	if err := validateIssueStatus(in.Status); err != nil {
		return nil, err
	}
	issueRef, err := resolveIssueRef(ctx, client, in.Issue)
	if err != nil {
		return nil, fmt.Errorf("resolve issue: %w", err)
	}
	var result map[string]any
	if err := client.PutJSON(ctx, "/api/issues/"+url.PathEscape(issueRef.ID), map[string]any{"status": in.Status}, &result); err != nil {
		return nil, fmt.Errorf("update status: %w", err)
	}
	return result, nil
}

func mcpIssueAssign(ctx context.Context, client *cli.APIClient, in mcpIssueAssignInput) (map[string]any, error) {
	hasAssignee := strings.TrimSpace(in.Assignee) != ""
	if hasAssignee == in.Unassign {
		return nil, errors.New("pass exactly one of assignee or unassign")
	}
	issueRef, err := resolveIssueRef(ctx, client, in.Issue)
	if err != nil {
		return nil, fmt.Errorf("resolve issue: %w", err)
	}
	body := map[string]any{"assignee_type": nil, "assignee_id": nil}
	if hasAssignee {
		assigneeType, assigneeID, err := resolveAssignee(ctx, client, in.Assignee, issueAssigneeKinds)
		if err != nil {
			return nil, fmt.Errorf("resolve assignee: %w", err)
		}
		body["assignee_type"] = assigneeType
		body["assignee_id"] = assigneeID
	}
	var result map[string]any
	if err := client.PutJSON(ctx, "/api/issues/"+url.PathEscape(issueRef.ID), body, &result); err != nil {
		return nil, fmt.Errorf("assign issue: %w", err)
	}
	return result, nil
}

func mcpIssueCommentAdd(ctx context.Context, client *cli.APIClient, in mcpIssueCommentAddInput) (map[string]any, error) {
	if strings.TrimSpace(in.Content) == "" {
		return nil, errors.New("content is required")
	}
	var tooLong *fieldlimit.TooLongError
	if errors.As(fieldlimit.CheckCommentContent(in.Content, ""), &tooLong) {
		return nil, fmt.Errorf("comment content is %d characters, over the %d-character limit", tooLong.Actual, tooLong.Max)
	}
	issueRef, err := resolveIssueRef(ctx, client, in.Issue)
	if err != nil {
		return nil, fmt.Errorf("resolve issue: %w", err)
	}
	body := map[string]any{"content": in.Content}
	if in.ParentID != "" {
		body["parent_id"] = in.ParentID
	}
	var result map[string]any
	if err := client.PostJSON(ctx, "/api/issues/"+url.PathEscape(issueRef.ID)+"/comments", body, &result); err != nil {
		return nil, fmt.Errorf("add comment: %w", err)
	}
	return result, nil
}
