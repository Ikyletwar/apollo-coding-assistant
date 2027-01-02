package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/redact"
)

// Boundary enforces project-root containment and provides safe atomic writes
// and pre-mutation snapshots for a project workspace.
type Boundary struct {
	root string
}

// NewBoundary resolves and validates the canonical project root path.
func NewBoundary(root string) (*Boundary, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("project root is required")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve project root: %w", err)
	}
	evalRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil, fmt.Errorf("evaluate project root symlinks: %w", err)
	}
	info, err := os.Stat(evalRoot)
	if err != nil {
		return nil, fmt.Errorf("stat project root: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("project root %q is not a directory", evalRoot)
	}
	return &Boundary{root: filepath.Clean(evalRoot)}, nil
}

// Root returns the canonical project root directory.
func (b *Boundary) Root() string {
	return b.root
}

// Resolve resolves targetPath against project root and reports whether the
// canonical target lies strictly inside or at the project root.
func (b *Boundary) Resolve(targetPath string) (canonicalPath string, relSlash string, inside bool, err error) {
	p := strings.TrimSpace(targetPath)
	if p == "" {
		return "", "", false, fmt.Errorf("path is required")
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(b.root, p)
	}
	absPath, err := filepath.Abs(p)
	if err != nil {
		return "", "", false, fmt.Errorf("resolve path: %w", err)
	}

	resolved, err := resolveWithExistingAncestor(absPath)
	if err != nil {
		return "", "", false, err
	}
	resolved = filepath.Clean(resolved)

	sep := string(filepath.Separator)
	inRoot := resolved == b.root || strings.HasPrefix(resolved, b.root+sep)
	if inRoot {
		rel, relErr := filepath.Rel(b.root, resolved)
		if relErr != nil {
			return "", "", false, fmt.Errorf("compute relative path: %w", relErr)
		}
		relSlash = filepath.ToSlash(rel)
	} else {
		relSlash = filepath.ToSlash(resolved)
	}
	return resolved, relSlash, inRoot, nil
}

func resolveWithExistingAncestor(target string) (string, error) {
	if eval, err := filepath.EvalSymlinks(target); err == nil {
		return eval, nil
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("evaluate symlinks for %q: %w", target, err)
	}

	cur := target
	var suffix []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("no existing ancestor for %q", target)
		}
		suffix = append(suffix, filepath.Base(cur))
		if evalParent, err := filepath.EvalSymlinks(parent); err == nil {
			parts := append([]string{evalParent}, reverseStrings(suffix)...)
			return filepath.Join(parts...), nil
		} else if !os.IsNotExist(err) {
			return "", fmt.Errorf("evaluate ancestor symlinks for %q: %w", parent, err)
		}
		cur = parent
	}
}

func reverseStrings(items []string) []string {
	out := make([]string, len(items))
	for i := range items {
		out[i] = items[len(items)-1-i]
	}
	return out
}

// AuthorizeRead checks whether reading canonicalPath is allowed under the active mode.
func (b *Boundary) AuthorizeRead(ctx context.Context, sess *SessionContext, canonicalPath string, inside bool) error {
	mode := sess.getMode()
	if inside || mode == ModeAdmin {
		return nil
	}
	if mode == ModePlan {
		return fmt.Errorf("read outside project root blocked in plan mode: %s", canonicalPath)
	}
	return requestApproval(ctx, sess, ApprovalRequest{
		Mode:     mode,
		ToolName: "read_file",
		Path:     canonicalPath,
		Summary:  fmt.Sprintf("Read file outside project root: %s", canonicalPath),
	})
}

// AuthorizeWrite checks whether mutating canonicalPath (edit_file or write_file)
// is permitted under the active mode and obtains confirmation when required.
func (b *Boundary) AuthorizeWrite(ctx context.Context, sess *SessionContext, toolName, canonicalPath, relSlash string, inside bool) error {
	return b.AuthorizeWritePreview(ctx, sess, toolName, canonicalPath, relSlash, inside, "", "")
}

// AuthorizeWritePreview is AuthorizeWrite with optional human-review preview
// and unified diff details attached to the approval request.
func (b *Boundary) AuthorizeWritePreview(ctx context.Context, sess *SessionContext, toolName, canonicalPath, relSlash string, inside bool, preview, diff string) error {
	mode := sess.getMode()
	switch mode {
	case ModePlan:
		// Allow writing/editing a planning artifact inside .apollo/plan.md if desired.
		if inside && relSlash == ".apollo/plan.md" {
			return nil
		}
		return fmt.Errorf("%s is read-only in plan mode (target: %s)", toolName, canonicalPath)

	case ModeAdmin:
		return nil

	case ModeYOLO:
		if !inside {
			return requestApproval(ctx, sess, ApprovalRequest{
				Mode:        mode,
				ToolName:    toolName,
				Path:        canonicalPath,
				Summary:     fmt.Sprintf("Modify file outside project root in YOLO mode: %s", canonicalPath),
				Preview:     preview,
				Diff:        diff,
				Destructive: true,
			})
		}
		return nil

	case ModeNormal:
		outsideNote := ""
		if !inside {
			outsideNote = " [OUTSIDE PROJECT ROOT]"
		}
		return requestApproval(ctx, sess, ApprovalRequest{
			Mode:     ModeNormal,
			ToolName: toolName,
			Path:     canonicalPath,
			Summary:  fmt.Sprintf("Execute %s on %s%s", toolName, canonicalPath, outsideNote),
			Preview:  preview,
			Diff:     diff,
		})
	default:
		return fmt.Errorf("%s blocked in unknown permission mode %q (target: %s)", toolName, mode, canonicalPath)
	}
}

func requestApproval(ctx context.Context, sess *SessionContext, req ApprovalRequest) error {
	if sess == nil || sess.Approve == nil {
		if sess != nil {
			sess.SetApprovalSource("unavailable")
		}
		return fmt.Errorf("approval required for %s (%s), but no approval handler is configured", req.ToolName, req.Path)
	}
	secrets := sess.getSecretValues()
	req.Path = redact.Text(req.Path, secrets)
	req.Summary = redact.Text(req.Summary, secrets)
	req.Preview = redact.Text(req.Preview, secrets)
	req.Diff = redact.Text(req.Diff, secrets)
	ok, err := sess.Approve(ctx, req)
	if err != nil {
		sess.SetApprovalSource("error")
		return fmt.Errorf("approval prompt failed: %w", err)
	}
	if !ok {
		sess.SetApprovalSource("denied")
		return fmt.Errorf("operation denied by user for %s (%s)", req.ToolName, req.Path)
	}
	sess.SetApprovalSource("user")
	return nil
}

const maxSnapshotBytes = 16 * 1024 * 1024

// RecordSnapshot captures the pre-modification state of canonicalPath for the
// current session turn so /undo can restore it atomically. Files larger than
// maxSnapshotBytes are refused rather than consuming unbounded memory/SQLite
// storage without a reliable undo copy.
func (b *Boundary) RecordSnapshot(sess *SessionContext, canonicalPath string) error {
	if sess == nil || sess.Snapshots == nil || sess.SessionID == "" {
		return nil
	}
	snapPath := canonicalPath
	if rel, err := filepath.Rel(b.root, canonicalPath); err == nil && rel != "." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != ".." {
		snapPath = filepath.ToSlash(rel)
	}

	snap := db.Snapshot{
		SessionID: sess.SessionID,
		Turn:      sess.Turn,
		Path:      snapPath,
	}

	info, err := os.Stat(canonicalPath)
	if os.IsNotExist(err) {
		snap.Exists = false
		snap.Mode = 0644
		snap.Content = []byte{}
		return sess.Snapshots.SaveSnapshot(snap)
	}
	if err != nil {
		return fmt.Errorf("stat before snapshot: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("cannot snapshot directory %q", canonicalPath)
	}
	if info.Size() > maxSnapshotBytes {
		return fmt.Errorf("refusing to modify %q: file size %d exceeds undo snapshot limit %d bytes", canonicalPath, info.Size(), maxSnapshotBytes)
	}

	data, err := os.ReadFile(canonicalPath)
	if err != nil {
		return fmt.Errorf("read before snapshot: %w", err)
	}
	snap.Exists = true
	snap.Mode = uint32(info.Mode().Perm())
	snap.Content = data
	return sess.Snapshots.SaveSnapshot(snap)
}

// AtomicWriteFile writes data to canonicalPath using a temp file in the same
// directory followed by os.Rename so partial writes never corrupt target files.
func AtomicWriteFile(canonicalPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(canonicalPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create parent directory: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".apollo-tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}

	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpName, canonicalPath); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("rename temp file into place: %w", err)
	}
	return nil
}

// boundApprovalPreview limits human-review preview/diff payloads so an
// approval prompt cannot be flooded by a multi-megabyte change.
func boundApprovalPreview(s string) string {
	const maxApprovalPreviewBytes = 12000
	if len(s) <= maxApprovalPreviewBytes {
		return s
	}
	cut := s[:maxApprovalPreviewBytes]
	for len(cut) > 0 && cut[len(cut)-1]&0xC0 == 0x80 {
		cut = cut[:len(cut)-1]
	}
	return cut + "\n... [preview truncated]"
}
