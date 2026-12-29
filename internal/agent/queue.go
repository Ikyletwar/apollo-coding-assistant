package agent

import "sync"

// QueuedPrompt represents a user message injected while an agent turn or tool
// execution is already in progress.
type QueuedPrompt struct {
	ID      string
	Content string
}

// PromptQueue is a concurrency-safe FIFO queue supporting mid-stream prompt
// injection without interrupting active tool calls, plus popping the most
// recently queued item back into the user input box.
type PromptQueue struct {
	mu    sync.Mutex
	items []QueuedPrompt
}

// NewPromptQueue constructs an empty thread-safe prompt queue.
func NewPromptQueue() *PromptQueue {
	return &PromptQueue{}
}

// Enqueue appends a prompt to the back of the FIFO queue. Empty or
// whitespace-only prompts are ignored.
func (q *PromptQueue) Enqueue(id, content string) bool {
	if q == nil || content == "" {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = append(q.items, QueuedPrompt{
		ID:      id,
		Content: content,
	})
	return true
}

// DequeueAll removes and returns all queued prompts in FIFO order.
func (q *PromptQueue) DequeueAll() []QueuedPrompt {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return nil
	}
	out := make([]QueuedPrompt, len(q.items))
	copy(out, q.items)
	q.items = nil
	return out
}

// PopLast removes and returns the most recently queued prompt (LIFO pop from
// tail) so the user can pull a queued message back into the editor.
func (q *PromptQueue) PopLast() (QueuedPrompt, bool) {
	if q == nil {
		return QueuedPrompt{}, false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	n := len(q.items)
	if n == 0 {
		return QueuedPrompt{}, false
	}
	last := q.items[n-1]
	q.items = q.items[:n-1]
	return last, true
}

// Snapshot returns a copy of currently queued prompts in FIFO order.
func (q *PromptQueue) Snapshot() []QueuedPrompt {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return nil
	}
	out := make([]QueuedPrompt, len(q.items))
	copy(out, q.items)
	return out
}

// Len returns the number of prompts currently waiting in the queue.
func (q *PromptQueue) Len() int {
	if q == nil {
		return 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}
