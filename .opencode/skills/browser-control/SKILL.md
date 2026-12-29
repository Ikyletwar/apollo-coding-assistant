---
name: browser-control
description: Read or organize open browser tabs, open URLs, search recent history, or find text in a page.
---

# Browser Control

## Trigger & Purpose
ALWAYS use this skill when a task requires reading or organizing the user's open browser tabs, opening a URL, checking recent history, or finding text in a page. Use only the listed browser-control tools; they expose no click, typing, navigation-in-tab, or DOM-selector actions.

## Core Workflow (Strict Loop)
1. **Identify:** Call `get-list-of-open-tabs`; use `offset`/`limit` when needed. For history tasks, call `get-recent-browser-history` instead.
2. **Select/open:** Choose the matching `tabId`, or call `open-browser-tab` with the requested URL.
3. **Read minimally:** Call `get-tab-web-content` for page text and links. Use `offset` only after truncation and only if more content is needed.
4. **Act:** Use `find-highlight-in-browser-tab` for locating existing text; use tab organization tools only when requested. These tools cannot interact with page controls.
5. **Verify:** Re-read tab content or the tab list after changes. Screenshot only when visual state is essential.

## Tool Reference Cheat-Sheet

| Tool Name | Required Args | When to use |
|---|---|---|
| `capture-tab-screenshot` | `tabId: number`; optional `format?: "jpeg"\|"png"`, `quality?: number`, `scale?: number` | Inspect visual state; requires per-tab authorization |
| `close-browser-tabs` | `tabIds: number[]` | Close explicitly requested tabs |
| `find-highlight-in-browser-tab` | `tabId: number`, `queryPhrase: string` | Find and highlight existing page text |
| `get-list-of-open-tabs` | none; optional `offset?: number`, `limit?: number` | Identify tabs and IDs |
| `get-recent-browser-history` | none; optional `searchQuery?: string` | Retrieve or search recent history |
| `get-tab-web-content` | `tabId: number`; optional `offset?: number` | Read page text and links |
| `group-browser-tabs` | `tabIds: number[]`; optional `isCollapsed?: boolean`, `groupColor?: "grey"\|"blue"\|"red"\|"yellow"\|"green"\|"pink"\|"purple"\|"cyan"\|"orange"`, `groupTitle?: string` | Group requested tabs |
| `open-browser-tab` | `url: string` | Open a requested website |
| `reorder-browser-tabs` | `tabOrder: number[]` | Reorder tabs as requested |

## Token-Saving Rules (CRITICAL)
- NEVER dump raw HTML; no tool provides it.
- NEVER capture full-page screenshots unless strictly necessary. Screenshot is visible-area only; default JPEG is smaller.
- ALWAYS use `get-tab-web-content` as the lightest page-reading method; request later offsets only when truncated and necessary.
- Use targeted `queryPhrase` with `find-highlight-in-browser-tab`; avoid screenshots for text lookup.
- Limit tab-list pagination to the range needed. Do not repeat calls when existing output answers the task.

## Error Recovery & Edge Cases
- **Element/control not found:** Page controls cannot be clicked or selected with these tools. Read page text/links, try a precise existing-text phrase, or state the limitation; do not invent tool calls.
- **Page/tab unavailable or timeout:** Re-fetch the open-tab list, confirm the `tabId`, then retry once. Open the requested URL in a new tab if appropriate.
- **Modal blocks interaction:** No interaction tool is available. Use the authorized screenshot to inspect if needed; report the blocker or ask the user to dismiss it.
- **Screenshot authorization error:** Ask the user to authorize that tab via the extension toolbar while it is open, then retry; authorization ends on navigation or close.
- **Content truncated:** Continue with `get-tab-web-content` using the returned next offset only when needed.

## Few-Shot Execution Example
**Goal:** Find “Billing” in an open tab → **Tool Call 1:** `get-list-of-open-tabs({})` → **Tool Call 2:** `find-highlight-in-browser-tab({tabId: 12, queryPhrase: "Billing"})` → **Done:** Report the result.
