package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/katbyte/embyfin-mcp/sdk/embyfin"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
)

// taskLookup is how long reading a task from the server may take before the person is asked about a call that names it.
const taskLookup = 30 * time.Second

// beforeAsk gives a tool a say over one call before the person is asked about it under --ask. The three write tools that delete on some calls
// only use it to refuse such a call when deletes are off, as they would after a yes, and to say what is at stake in this very call. It is set
// where the tool is queued, so a registry that holds only some tools names none it lacks.
func (r *registry) beforeAsk(tool string, say func(context.Context, mcpregistry.AskedCall) (mcpregistry.AskedCall, error)) {
	r.queued()
	r.asks[tool] = say
}

// sent reads a call's arguments into in, and reports whether they read. The registry has checked them against what the tool takes by then.
func sent(call mcpregistry.AskedCall, in any) bool {
	return json.Unmarshal(call.Arguments, in) == nil
}

func (r *registry) beforeLibraryEdit(_ context.Context, call mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
	var in struct {
		Library     string   `json:"library"`
		RemovePaths []string `json:"remove_paths"`
	}
	if !sent(call, &in) || len(in.RemovePaths) == 0 {
		return call, nil
	}

	call.Risk = "Every item under a folder taken out is dropped. The files stay."

	return call, r.refuseFolderRemoval(in.Library, in.RemovePaths)
}

func (r *registry) beforeTaskRun(ctx context.Context, call mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
	var in struct {
		Task string `json:"task"`
	}
	if !sent(call, &in) {
		return call, nil
	}

	task, err := r.taskAsked(ctx, in.Task)
	if err != nil {
		return call, err
	}

	// the server's own words come last, so a long one is what gets cut
	call.Risk = "The library scan drops every item whose file is gone."
	if !task.IsLibraryScan() {
		call.Risk = "It cannot be undone: " + whatTask(task) + "."
	}

	return call, r.refuseTaskRun(task)
}

func (r *registry) beforeTaskEdit(ctx context.Context, call mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
	var in struct {
		Task     string   `json:"task"`
		Triggers []string `json:"triggers"`
	}
	if !sent(call, &in) {
		return call, nil
	}

	task, err := r.taskAsked(ctx, in.Task)
	if err != nil {
		return call, err
	}
	for _, text := range in.Triggers {
		if _, err := embyfin.ParseTaskTrigger(text); err != nil {
			return call, err
		}
	}

	if len(task.Triggers) == 0 && len(in.Triggers) > 0 && !task.IsLibraryScan() {
		call.Risk = "Nothing starts it now, and it cannot be undone: " + whatTask(task) + "."
	}

	return call, r.refuseFirstTrigger(task, len(in.Triggers))
}

// taskAsked is the task a call names, read from the server before the person is asked: only the server knows whether it is the library scan.
func (r *registry) taskAsked(ctx context.Context, nameOrID string) (*embyfin.Task, error) {
	ctx, cancel := context.WithTimeout(ctx, taskLookup)
	defer cancel()

	return r.client.FindTask(ctx, nameOrID)
}

// whatTask is a task by name and the server's own words for what it does.
func whatTask(task *embyfin.Task) string {
	what := task.Category
	if task.Description != "" {
		what += ": " + strings.TrimRight(task.Description, ". ")
	}
	if what == "" {
		return task.Name
	}

	return task.Name + " (" + what + ")"
}

// refuseTaskRun is why a task is not started: without --enable-delete only the library scan is.
func (r *registry) refuseTaskRun(task *embyfin.Task) error {
	if r.opts.EnableDelete || task.IsLibraryScan() {
		return nil
	}

	what := task.Category
	if task.Description != "" {
		what += ": " + task.Description
	}

	return fmt.Errorf("refusing to start %q (%s) without --enable-delete: a task other than the library scan can delete or rewrite files, clear watch state or install updates, which no tool undoes. Nothing was started; embyfin-mcp started with --enable-delete runs it", task.Name, what)
}

// refuseFirstTrigger is why a task that nothing starts is not given the triggers asked for: for any task but the library scan that is the same
// as running it, and needs --enable-delete as task_run does.
func (r *registry) refuseFirstTrigger(task *embyfin.Task, wanted int) error {
	if len(task.Triggers) > 0 || wanted == 0 || r.opts.EnableDelete || task.IsLibraryScan() {
		return nil
	}

	what := task.Category
	if task.Description != "" {
		what += ": " + task.Description
	}

	return fmt.Errorf("refusing to give %q (%s) a trigger without --enable-delete: nothing starts it now, and a task other than the library scan can delete or rewrite files, clear watch state or install updates, which no tool undoes. Nothing was changed; embyfin-mcp started with --enable-delete sets it", task.Name, what)
}

// refuseFolderRemoval is why folders are not taken out of a library: it drops every item under them, and needs --enable-delete.
func (r *registry) refuseFolderRemoval(library string, paths []string) error {
	if len(paths) == 0 || r.opts.EnableDelete {
		return nil
	}

	return fmt.Errorf("refusing to take %s out of %s without --enable-delete: a folder taken out drops every item under it, with %s. Nothing was changed; embyfin-mcp started with --enable-delete takes it out", strings.Join(paths, ", "), library, goneWithItems)
}
