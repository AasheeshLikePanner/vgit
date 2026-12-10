package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"time"

	"github.com/AasheeshLikePanner/vgit/repo"
	"github.com/AasheeshLikePanner/vgit/store"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type versionArgs struct {
	Rev string `json:"rev,omitempty" jsonschema:"Version hash, branch, label, or HEAD. Defaults to HEAD."`
}

type diffArgs struct {
	Before string `json:"before" jsonschema:"Earlier version hash, branch, or label."`
	After  string `json:"after" jsonschema:"Later version hash, branch, or label."`
}

type branchArgs struct {
	Name string `json:"name" jsonschema:"Branch name under agent/."`
	From string `json:"from,omitempty" jsonschema:"Version to branch from. Defaults to HEAD."`
}

type frameArgs struct {
	Rev   string `json:"rev,omitempty" jsonschema:"Version to play. Defaults to HEAD."`
	Frame int64  `json:"frame" jsonschema:"Zero-based timeline frame number."`
}

var commitHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

func cmdMCP(r *repo.Repo) error {
	if os.Getenv("VGIT_AUTHOR") == "" {
		r.Author = "vgit agent"
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "vgit", Version: "1.0.0"}, nil)
	s.AddReceivingMiddleware(safeTools)
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mcp.AddTool(s, &mcp.Tool{Name: "vgit_branches", Description: "List editing branches and their current commit hashes.", Annotations: readOnly},
		func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, map[string]any, error) {
			_, tips, err := r.Branches()
			return nil, map[string]any{"branches": tips}, err
		})
	mcp.AddTool(s, &mcp.Tool{Name: "vgit_read_version", Description: "Read a saved editing timeline, its stable item IDs and exact rational source times. Use the returned full commit hash as expect when proposing edits.", Annotations: readOnly},
		func(_ context.Context, _ *mcp.CallToolRequest, in versionArgs) (*mcp.CallToolResult, map[string]any, error) {
			t, c, err := r.Load(in.Rev)
			if err != nil {
				return nil, nil, err
			}
			return nil, map[string]any{"commit": c.Hash, "timeline": t, "version": c}, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "vgit_diff", Description: "Compare two saved editing versions and return the editorial changes.", Annotations: readOnly},
		func(_ context.Context, _ *mcp.CallToolRequest, in diffArgs) (*mcp.CallToolResult, map[string]any, error) {
			if in.Before == "" || in.After == "" {
				return nil, nil, errors.New("before and after versions are required")
			}
			a, ac, err := r.Load(in.Before)
			if err != nil {
				return nil, nil, err
			}
			b, bc, err := r.Load(in.After)
			if err != nil {
				return nil, nil, err
			}
			ch := repo.VersionDiff(a, b, ac, bc)
			return nil, map[string]any{"before": ac.Hash, "after": bc.Hash, "summary": tl.Summarize(ch), "changes": ch}, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "vgit_branch", Description: "Create a proposal branch under agent/. This leaves the editor's branch in place."},
		func(_ context.Context, _ *mcp.CallToolRequest, in branchArgs) (*mcp.CallToolResult, map[string]any, error) {
			if !repo.IsAgentBranch(in.Name) {
				return nil, nil, errors.New("proposal branch name must start with agent/")
			}
			h, err := r.Branch(in.Name, in.From)
			return nil, map[string]any{"branch": in.Name, "commit": h}, err
		})

	renderer := newRenderer(r)
	mcp.AddTool(s, &mcp.Tool{Name: "vgit_frame", Description: "Preview a saved version's actual playback as a JPEG at a zero-based timeline frame.", Annotations: readOnly},
		func(ctx context.Context, _ *mcp.CallToolRequest, in frameArgs) (*mcp.CallToolResult, any, error) {
			if in.Frame < 0 || in.Frame > 1_000_000_000 {
				return nil, nil, errors.New("frame is outside the timeline")
			}
			t, c, err := r.Load(in.Rev)
			if err != nil {
				return nil, nil, err
			}
			pieces, err := r.PlayPieces(t, c)
			if err != nil {
				return nil, nil, err
			}
			at := tl.I(in.Frame).Div(t.Rate)
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			jpeg, err := renderer.FrameIn(ctx, pieces, t.Rate, at)
			if err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.TextContent{Text: fmt.Sprintf("Version %s · frame %d", c.Hash, in.Frame)},
				&mcp.ImageContent{Data: jpeg, MIMEType: "image/jpeg"},
			}}, nil, nil
		})
	s.AddTool(&mcp.Tool{Name: "vgit_apply", Description: "Apply a batch of edits atomically to an agent/ branch. Set expect to the full commit hash you read. Rational source times are strings in seconds.",
		InputSchema: json.RawMessage(applyToolSchema)}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcpApply(r, req.Params.Arguments), nil
	})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return s.Run(ctx, &mcp.StdioTransport{})
}

// Report invalid timeline arithmetic as a tool error while leaving the
// client's session available for subsequent requests.
func safeTools(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
		if method != "tools/call" {
			return next(ctx, method, request)
		}
		var result mcp.Result
		var callErr error
		if err := tl.Safe(func() error {
			result, callErr = next(ctx, method, request)
			return nil
		}); err != nil {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
		}
		return result, callErr
	}
}

const applyToolSchema = `{
  "type":"object","required":["branch","expect","edits"],"additionalProperties":false,
  "properties":{
    "branch":{"type":"string","description":"Existing agent/ proposal branch"},
    "expect":{"type":"string","pattern":"^[0-9a-f]{64}$"},
    "message":{"type":"string"},
    "edits":{"type":"array","minItems":1,"items":{
      "type":"object","required":["op"],"additionalProperties":false,
      "properties":{
        "op":{"enum":["trim","rename","move","delete","insert","set","anchor"]},
        "id":{"type":"string","description":"Item ID for an existing clip"},
        "in":{"type":"string","description":"Source start in rational seconds, e.g. 13/2"},
        "out":{"type":"string","description":"Source end in rational seconds"},
        "name":{"type":"string"},
        "after":{"type":"string","description":"Story item to follow, or empty for the start"},
        "item":{"type":"object","description":"For insert: item with id, kind, media (existing timeline media ID), in, out, rate and optional name or anchor. Time and rate are rational strings."},
        "key":{"type":"string"},"value":{},
        "anchor":{"type":["object","null"],"description":"Parent item ID, rational offset, lane and how. Null returns the item to the storyline."},
        "detach":{"type":"boolean"}
      }
    }}
  }
}`

func mcpApply(r *repo.Repo, raw json.RawMessage) *mcp.CallToolResult {
	fail := func(code string, err error) *mcp.CallToolResult {
		return &mcp.CallToolResult{IsError: true, StructuredContent: map[string]any{"code": code, "message": err.Error()},
			Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}
	}
	var in struct {
		Branch  string     `json:"branch"`
		Expect  store.Hash `json:"expect"`
		Edits   []tl.Edit  `json:"edits"`
		Message string     `json:"message"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil {
		return fail("invalid_arguments", err)
	}
	if !repo.IsAgentBranch(in.Branch) || !commitHash.MatchString(string(in.Expect)) || len(in.Edits) == 0 {
		return fail("invalid_arguments", errors.New("an agent/ branch, full expect hash, and edits are required"))
	}
	for _, edit := range in.Edits {
		if edit.Op == "media" || edit.Media != nil {
			return fail("invalid_arguments", errors.New("use media that is already in the version you read"))
		}
	}
	h, changes, err := r.Apply(in.Branch, in.Expect, in.Edits, strings.TrimSpace(in.Message))
	if err != nil {
		if errors.Is(err, store.ErrStale) {
			return fail("stale", fmt.Errorf("%w; read the latest branch version before retrying", err))
		}
		return fail("edit_rejected", err)
	}
	result := map[string]any{"commit": h, "changes": changes, "summary": tl.Summarize(changes)}
	b, err := json.Marshal(result)
	if err != nil {
		return fail("result_error", err)
	}
	return &mcp.CallToolResult{StructuredContent: result, Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}
}

func cmdPolicy(r *repo.Repo, fs *flag.FlagSet, asJSON *bool, args []string) error {
	approval := fs.Bool("agent-approval", false, "require review approval before bringing agent edits into editor branches")
	if len(parse(fs, args)) != 0 {
		return errors.New("usage: vgit policy [-agent-approval=true|false] [-json]")
	}
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == "agent-approval" })
	if set {
		if err := r.SetPolicy(repo.Policy{AgentApproval: *approval}); err != nil {
			return err
		}
	}
	p, err := r.Policy()
	if err != nil {
		return err
	}
	out(*asJSON, p, func() {
		if p.AgentApproval {
			fmt.Println("Agent edits require playback approval before entering editor branches.")
		} else {
			fmt.Println("Agent edits can enter editor branches without approval.")
		}
	})
	return nil
}
