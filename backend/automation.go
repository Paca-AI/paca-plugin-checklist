package main

import (
	"encoding/json"
	"strings"

	plugin "github.com/Paca-AI/plugin-sdk-go"
)

// This file implements the automation-graph Action node this plugin
// contributes, registered in Init via ctx.Action and declared in the
// "automation" block of plugin.json.
//
// The node type is namespaced under the plugin's short name, "checklist"
// (the last dot-separated segment of the plugin ID "com.paca.checklist").

const (
	// automationActionAddChecklist adds a checklist with a fixed list of
	// items to the action's task. Together with a create_task action and a
	// "children" target it turns a recurring automation into a recurring
	// routine: every new task arrives with the same steps to tick off.
	automationActionAddChecklist = "checklist.add_checklist"

	// Bounds on what one action may create, so a pasted document cannot
	// turn into thousands of rows on every run.
	maxActionItems      = 100
	maxActionTitleRunes = 500
)

// registerAutomationNodes wires this plugin's Action handler into ctx.
// Called once from Init.
func (p *checklistPlugin) registerAutomationNodes(ctx *plugin.Context) {
	ctx.Action(automationActionAddChecklist, p.actionAddChecklist)
}

// parseChecklistItems turns the action's "items" text into item titles: one
// per line, blank lines dropped, and a leading list marker ("- ", "* ",
// "[ ] ", "1. ") removed so a list pasted from a document works as is.
func parseChecklistItems(text string) []string {
	var items []string
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		title := stripListMarker(strings.TrimSpace(line))
		if title == "" {
			continue
		}
		items = append(items, truncateRunes(title, maxActionTitleRunes))
	}
	return items
}

func stripListMarker(s string) string {
	for _, prefix := range []string{"- [ ] ", "* [ ] ", "[ ] ", "- ", "* ", "• "} {
		if strings.HasPrefix(s, prefix) {
			return strings.TrimSpace(s[len(prefix):])
		}
	}
	// "1. " / "12) "
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(s) && (s[i] == '.' || s[i] == ')') && s[i+1] == ' ' {
		return strings.TrimSpace(s[i+2:])
	}
	return s
}

func truncateRunes(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit])
}

// ─── Action: checklist.add_checklist ──────────────────────────────────────────

func (p *checklistPlugin) actionAddChecklist(req *plugin.ActionRequest) plugin.ActionResult {
	var cfg struct {
		Title string `json:"title"`
		Items string `json:"items"`
	}
	if err := json.Unmarshal(req.Config, &cfg); err != nil {
		return plugin.ActionResult{Applied: false, Error: "invalid config"}
	}
	title := truncateRunes(strings.TrimSpace(cfg.Title), maxActionTitleRunes)
	if title == "" {
		return plugin.ActionResult{Applied: false, Error: "config.title is required"}
	}
	items := parseChecklistItems(cfg.Items)
	if len(items) > maxActionItems {
		return plugin.ActionResult{Applied: false, Error: "config.items has more than 100 lines"}
	}
	if req.Task.ID == "" {
		return plugin.ActionResult{Applied: false, Error: "the action needs a task"}
	}

	// Idempotent per task and title: the engine can retry an action, and a
	// recurring automation that targets "children" visits the tasks of
	// earlier runs again. A task that already has a checklist with this
	// title is left alone. Titles are compared in Go, and the next position
	// is computed in Go too, so the same code runs against the plugintest
	// in-memory DB, which has no aggregates.
	existing, err := p.db.Query(`SELECT title, position FROM task_checklists WHERE task_id = $1`, req.Task.ID)
	if err != nil {
		return plugin.ActionResult{Applied: false, Error: "list checklists: " + err.Error()}
	}
	nextPos := 0
	for _, row := range existing.Rows {
		sc := newRowScanner(existing.Columns, row)
		if sc.str("title") == title {
			return plugin.ActionResult{Applied: false}
		}
		if pos := sc.intVal("position"); pos >= nextPos {
			nextPos = pos + 1
		}
	}

	now := nowStr()
	inserted, err := p.db.Query(
		`INSERT INTO task_checklists (task_id, title, position, created_by, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		req.Task.ID, title, nextPos, nil, now, now,
	)
	if err != nil || len(inserted.Rows) == 0 {
		msg := "no id returned"
		if err != nil {
			msg = err.Error()
		}
		return plugin.ActionResult{Applied: false, Error: "insert checklist: " + msg}
	}
	checklistID := newRowScanner(inserted.Columns, inserted.Rows[0]).str("id")
	for i, item := range items {
		if _, err := p.db.Exec(
			`INSERT INTO task_checklist_items (checklist_id, title, is_checked, assignee_id, position, created_by, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			checklistID, item, false, nil, i, nil, now, now,
		); err != nil {
			return plugin.ActionResult{Applied: true, Error: "insert checklist item: " + err.Error()}
		}
	}
	return plugin.ActionResult{Applied: true}
}
