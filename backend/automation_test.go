package main

import (
	"reflect"
	"testing"

	plugin "github.com/Paca-AI/plugin-sdk-go"
	"github.com/Paca-AI/plugin-sdk-go/plugintest"
)

func addChecklistReq(taskID string, cfg any) plugintest.ActionRequest {
	return plugintest.ActionRequest{Task: plugin.TaskSnapshot{ID: taskID}}.WithJSONConfig(cfg)
}

// seededColumns mirrors the column order setupPlugin seeds each table with.
var seededColumns = map[string][]string{
	"task_checklists":      {"id", "task_id", "title", "position", "created_by", "created_at", "updated_at"},
	"task_checklist_items": {"id", "checklist_id", "title", "is_checked", "assignee_id", "position", "created_by", "created_at", "updated_at"},
}

func checklistRows(t *testing.T, tc *plugintest.Context, table string) []map[string]any {
	t.Helper()
	cols := seededColumns[table]
	var out []map[string]any
	for _, row := range tc.DB.AllRows(table) {
		m := map[string]any{}
		for i, c := range cols {
			if i < len(row) {
				m[c] = row[i]
			}
		}
		out = append(out, m)
	}
	return out
}

func TestParseChecklistItems(t *testing.T) {
	got := parseChecklistItems("Open the till\r\n\n- Count the float\n* [ ] Check the display\n  3. Lock the stock room  \n12) Send the report\n[ ] Lights off\n• Alarm on\n-not a marker")
	want := []string{"Open the till", "Count the float", "Check the display", "Lock the stock room", "Send the report", "Lights off", "Alarm on", "-not a marker"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("items = %q, want %q", got, want)
	}
	if got := parseChecklistItems("  \n\n"); len(got) != 0 {
		t.Fatalf("blank text gave %q", got)
	}
}

func TestActionAddChecklist_CreatesChecklistWithItemsInOrder(t *testing.T) {
	tc := setupPlugin(t)
	result := tc.RunAction(automationActionAddChecklist, addChecklistReq(testTaskID, map[string]any{
		"title": "Closing routine",
		"items": "Count the till\nLock the stock room\nAlarm on",
	}))
	if !result.Applied || result.Error != "" {
		t.Fatalf("result = %+v", result)
	}
	lists := checklistRows(t, tc, "task_checklists")
	if len(lists) != 1 || lists[0]["title"] != "Closing routine" || lists[0]["task_id"] != testTaskID {
		t.Fatalf("checklists = %v", lists)
	}
	items := checklistRows(t, tc, "task_checklist_items")
	if len(items) != 3 {
		t.Fatalf("expected 3 items, got %d", len(items))
	}
	byPos := map[int]string{}
	for _, it := range items {
		if it["checklist_id"] != lists[0]["id"] || it["is_checked"] != false {
			t.Errorf("item %v is not an unchecked item of the new checklist", it)
		}
		byPos[toInt(it["position"])] = it["title"].(string)
	}
	if byPos[0] != "Count the till" || byPos[1] != "Lock the stock room" || byPos[2] != "Alarm on" {
		t.Errorf("order = %v", byPos)
	}
}

func TestActionAddChecklist_IsIdempotentPerTaskAndTitle(t *testing.T) {
	tc := setupPlugin(t)
	req := addChecklistReq(testTaskID, map[string]any{"title": "Closing routine", "items": "A\nB"})
	if first := tc.RunAction(automationActionAddChecklist, req); !first.Applied {
		t.Fatalf("first run = %+v", first)
	}
	second := tc.RunAction(automationActionAddChecklist, req)
	if second.Applied || second.Error != "" {
		t.Fatalf("a repeated run must be a quiet no-op, got %+v", second)
	}
	if n := len(checklistRows(t, tc, "task_checklists")); n != 1 {
		t.Fatalf("%d checklists after two runs, want 1", n)
	}
	if n := len(checklistRows(t, tc, "task_checklist_items")); n != 2 {
		t.Fatalf("%d items after two runs, want 2", n)
	}

	// A different title on the same task is a second checklist, placed after.
	other := tc.RunAction(automationActionAddChecklist, addChecklistReq(testTaskID, map[string]any{"title": "Opening routine"}))
	if !other.Applied {
		t.Fatalf("different title = %+v", other)
	}
	positions := map[string]int{}
	for _, l := range checklistRows(t, tc, "task_checklists") {
		positions[l["title"].(string)] = toInt(l["position"])
	}
	if positions["Closing routine"] != 0 || positions["Opening routine"] != 1 {
		t.Errorf("positions = %v", positions)
	}
}

func TestActionAddChecklist_RejectsBadConfig(t *testing.T) {
	tc := setupPlugin(t)
	lines := ""
	for i := 0; i <= maxActionItems; i++ {
		lines += "item\n"
	}
	for name, req := range map[string]plugintest.ActionRequest{
		"missing title":  addChecklistReq(testTaskID, map[string]any{"items": "A"}),
		"blank title":    addChecklistReq(testTaskID, map[string]any{"title": "   "}),
		"too many items": addChecklistReq(testTaskID, map[string]any{"title": "T", "items": lines}),
		"no task":        addChecklistReq("", map[string]any{"title": "T"}),
	} {
		result := tc.RunAction(automationActionAddChecklist, req)
		if result.Applied || result.Error == "" {
			t.Errorf("%s: expected an error, got %+v", name, result)
		}
	}
	if n := len(checklistRows(t, tc, "task_checklists")); n != 0 {
		t.Fatalf("rejected configs created %d checklists", n)
	}
}

func toInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return -1
}
