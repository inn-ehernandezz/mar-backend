---
name: todo-tracker
description: Manage project tasks via MCP when asked to list, add, update, start, complete, block, move or delete todos. Do not use for general planning.
metadata:
  author: MAR Backend maintainers
  tags: todo, task-management, mcp
---

# TODO Tracker

## Purpose

Manage the active project's TODO tasks through the `todo-mcp` MCP server
(alias `todo-extension`) so the editor extension state and UI stay in sync.
Use it for any request to view, add, update, start, complete, block, move or
delete tasks.

**MANDATORY: never edit the `.todo` file directly.** Direct file edits bypass
extension state and break real-time UI synchronization.

**Do NOT use** for: editing `.todo` by hand, tracking non-task work, or
answering code, architecture or security questions (use the repository rules and
normal tools for those).

## Prerequisites

- The `todo-mcp` server configured for the workspace (see `.cursor/mcp.json`
  and `.vscode/mcp.json`). It runs locally over stdio and needs no API key.
- If `todo-mcp` is unavailable, use the `todo-extension` alias.

## Tools

Invoke these tools on `todo-mcp` (alias `todo-extension`) through the client's MCP dispatcher (`call_mcp_tool` where available). Never substitute a file edit.

### `todo_get_tasks`
List tasks with their IDs, categories and due dates. Run this first to resolve
the exact IDs before updating or deleting.
Categories: `ALL`, `TODO`, `Active`, `Backlog`, `Blocked`, `Completed`.
```json
{ "category": "ALL" }
```

### `todo_add_tasks`
Create one or more tasks. `dueDate` is optional (`YYYY-MM-DD`).
```json
{ "tasks": [ { "title": "Task title", "category": "TODO", "dueDate": "YYYY-MM-DD" } ] }
```

### `todo_update_tasks`
Bulk-update existing tasks (move category, rename, change due date).
```json
{ "updates": [ { "id": "<exact task ID>", "category": "Active", "title": "Revised title", "dueDate": "YYYY-MM-DD" } ] }
```

### `todo_delete_tasks`
Delete tasks by ID.
```json
{ "ids": ["<id1>", "<id2>"] }
```

### `todo_clear_category`
Preview with `confirm: false`. Delete only with explicit user approval and `confirm: true`. `ALL` clears every category; it is not a category for adding or moving tasks.
```json
{ "category": "Blocked", "confirm": true }
```

### `todo_move_category`
Move all tasks from one category to another.
```json
{ "fromCategory": "Backlog", "toCategory": "Active" }
```

## Error handling

- Missing or wrong `id`: call `todo_get_tasks` first and use the exact IDs.
- For bulk updates include only the fields the user asked to change.
- Unknown category: use one of the documented category values.

## Limitations

- Operates only on the active workspace's task store.
- Cannot create or delete categories; it only moves, updates or deletes tasks.

## Troubleshooting

- Changes not visible in the UI: confirm you used the MCP tools and not a file edit.
- Server not found: verify `todo-mcp` is enabled, otherwise use `todo-extension`.
