package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Polign/recall"
)

// The agent commands are for a person looking at agents from outside their
// run: which ones have records (list), where one stands (show), and closing a
// tool call that only a person can confirm (settle). list and show read only
// and take no lease.

const agentUsage = `Usage: recall agent <list | show | settle> [options]

  list                       agents with a working state or an open tool call
  show <agent-id>            where one agent stands, and its open tool calls
  settle <agent-id> <seq>    close an open tool call with what happened to it`

func cmdAgent(global *dbFlags, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(agentUsage)
	}
	switch args[0] {
	case "list":
		return cmdAgentList(global, args[1:], out)
	case "show":
		return cmdAgentShow(global, args[1:], out)
	case "settle":
		return cmdAgentSettle(global, args[1:], out)
	case "-h", "-help", "--help", "help":
		fmt.Fprintln(out, agentUsage)
		return nil
	}
	return fmt.Errorf("agent: unknown command %q\n%s", args[0], agentUsage)
}

// leadingArgs splits off the arguments before the first flag, so an id can
// come before the options as well as after them.
func leadingArgs(args []string) (lead, rest []string) {
	for i, a := range args {
		if strings.HasPrefix(a, "-") {
			return args[:i], args[i:]
		}
	}
	return args, nil
}

func cmdAgentList(global *dbFlags, args []string, out io.Writer) error {
	fs, sub, collection, dir, asJSON := readFlags("agent list", "[options]")
	if ok, err := parseFlags(fs, args); !ok {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("agent list: unexpected argument %q", fs.Arg(0))
	}
	mem, err := openCLIMemory(global, sub, *collection, *dir, "agent list")
	if err != nil {
		return err
	}
	list, err := mem.client.Agents(context.Background(), "")
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(out, list)
	}
	if len(list.Agents) == 0 {
		fmt.Fprintf(out, "No agents in %s.\n", list.Collection)
		return nil
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "AGENT\tOPEN CALLS\tSTATE\tWRITTEN\tGOAL")
	for _, a := range list.Agents {
		state, written := "-", "-"
		if a.StateVersion > 0 {
			state, written = "v"+strconv.FormatInt(a.StateVersion, 10), minute(a.UpdatedAt)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", a.AgentID, openCount(a.Open), state, written, oneLine(a.Goal, 60))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if list.Truncated {
		fmt.Fprintln(out, "The collection holds more than one listing reads; some agents or open calls are missing.")
	}
	return nil
}

// openCount is the open calls of one agent in brief: how many, and how many
// of them nobody could confirm.
func openCount(open []recall.Action) string {
	if len(open) == 0 {
		return "-"
	}
	unknown := 0
	for _, a := range open {
		if a.Status == recall.ActionUnknown {
			unknown++
		}
	}
	if unknown == 0 {
		return strconv.Itoa(len(open))
	}
	return fmt.Sprintf("%d (%d unconfirmed)", len(open), unknown)
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "-"
	}
	if r := []rune(s); len(r) > max {
		return string(r[:max-3]) + "..."
	}
	return s
}

func cmdAgentShow(global *dbFlags, args []string, out io.Writer) error {
	lead, rest := leadingArgs(args)
	fs, sub, collection, dir, asJSON := readFlags("agent show", "<agent-id> [options]")
	briefing := fs.Bool("briefing", false, "print the briefing the agent's next process would start from")
	if ok, err := parseFlags(fs, rest); !ok {
		return err
	}
	ids := append(lead, fs.Args()...)
	if len(ids) != 1 {
		fs.Usage()
		return errors.New("agent show: one agent id is required")
	}
	mem, err := openCLIMemory(global, sub, *collection, *dir, "agent show")
	if err != nil {
		return err
	}
	ctx := context.Background()
	// Deferred: read the records and leave the lease with whoever holds it.
	a, err := mem.client.Resume(ctx, recall.ResumeRequest{AgentID: ids[0], Deferred: true})
	if err != nil {
		return err
	}
	rc := a.Resumed()
	if *asJSON {
		return printJSON(out, map[string]any{"position": a.Position().String(), "context": rc})
	}
	if rc.Fresh {
		fmt.Fprintf(out, "Agent %s has no records in %s.\n", ids[0], a.Collection())
		return nil
	}
	if *briefing {
		fmt.Fprintln(out, rc.Briefing)
		return nil
	}
	fmt.Fprintf(out, "%s\n  position: %s (turns.calls.state)\n", rc.AgentID, a.Position())
	if ws := rc.WorkingState; ws != nil {
		fmt.Fprintf(out, "  working state: v%d, written %s\n", ws.Version, minute(ws.UpdatedAt))
		for _, f := range [][2]string{{"goal", ws.Goal}, {"focus", ws.Focus}, {"progress", ws.Progress}, {"last milestone", ws.LastMilestone}} {
			if f[1] != "" {
				fmt.Fprintf(out, "    %s: %s\n", f[0], oneLine(f[1], 200))
			}
		}
	} else {
		fmt.Fprintln(out, "  working state: none")
	}
	for _, p := range rc.Pointers {
		fmt.Fprintf(out, "  pointer: %s (%s)\n", p.Name, p.Type)
	}
	if len(rc.PendingActions) == 0 {
		fmt.Fprintln(out, "  open calls: none")
		return nil
	}
	fmt.Fprintf(out, "  open calls: %d\n", len(rc.PendingActions))
	for _, act := range rc.PendingActions {
		writeAction(out, act)
	}
	fmt.Fprintf(out, "Close one with: recall agent settle %s <seq> -status done|failed|abandoned\n", rc.AgentID)
	return nil
}

func writeAction(out io.Writer, act recall.Action) {
	status := string(act.Status)
	if act.Status == recall.ActionUnknown {
		status = "unconfirmed"
	}
	fmt.Fprintf(out, "    #%d %s (%s), %s, begun %s\n", act.Seq, act.Tool, act.Class, status, minute(act.StartedAt))
	if act.CallID != "" {
		fmt.Fprintf(out, "        call id: %s\n", act.CallID)
	}
	if act.Args != "" {
		fmt.Fprintf(out, "        args: %s\n", oneLine(act.Args, 200))
	}
	if act.Resolution != "" {
		fmt.Fprintf(out, "        note: %s\n", act.Resolution)
	}
}

func cmdAgentSettle(global *dbFlags, args []string, out io.Writer) error {
	lead, rest := leadingArgs(args)
	fs, sub, collection, dir, asJSON := readFlags("agent settle", "<agent-id> <seq> -status done|failed|abandoned [options]")
	status := fs.String("status", "", "what happened: done (it ran), failed (it ran and failed, or did not go through), abandoned (it did not run and nothing came of it)")
	result := fs.String("result", "", "with -status done: the call's result, as the agent would have read it")
	failure := fs.String("error", "", "with -status failed: what went wrong")
	note := fs.String("note", "", "how you know, kept on the record")
	if ok, err := parseFlags(fs, rest); !ok {
		return err
	}
	pos := append(lead, fs.Args()...)
	if len(pos) != 2 {
		fs.Usage()
		return errors.New("agent settle: an agent id and the call's seq are required")
	}
	seq, err := strconv.ParseInt(strings.TrimPrefix(pos[1], "#"), 10, 64)
	if err != nil || seq < 1 {
		return fmt.Errorf("agent settle: seq must be the call's number as agent show prints it, got %q", pos[1])
	}
	end := recall.ActionEnd{Status: recall.ActionStatus(*status), Result: *result, Error: *failure, Resolution: "settled by an operator"}
	switch end.Status {
	case recall.ActionDone:
		if *failure != "" {
			return errors.New("agent settle: -error goes with -status failed")
		}
	case recall.ActionFailed:
		if *result != "" {
			return errors.New("agent settle: -result goes with -status done")
		}
	case recall.ActionAbandoned:
		if *result != "" || *failure != "" {
			return errors.New("agent settle: -status abandoned takes neither -result nor -error")
		}
	default:
		return fmt.Errorf("agent settle: -status must be done, failed or abandoned, got %q", *status)
	}
	if n := strings.TrimSpace(*note); n != "" {
		end.Resolution += ": " + n
	}
	mem, err := openCLIMemory(global, sub, *collection, *dir, "agent settle")
	if err != nil {
		return err
	}
	ctx := context.Background()
	// The settle is a write, so it takes the lease like any other process
	// acting for the agent, and is refused while one is running.
	a, err := mem.client.Resume(ctx, recall.ResumeRequest{AgentID: pos[0], LeaseTTL: 30 * time.Second, NoKeepAlive: true})
	if err != nil {
		var held *recall.LeaseHeldError
		if errors.As(err, &held) {
			return fmt.Errorf("agent settle: %s is running: its lease is held by %q until %s. Stop that process, or let it settle the call itself", pos[0], held.Holder, held.Expires.UTC().Format(time.RFC3339))
		}
		return err
	}
	closed, err := a.Settle(ctx, seq, end)
	releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if rerr := a.Release(releaseCtx); err == nil {
		err = rerr
	}
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(out, closed)
	}
	fmt.Fprintf(out, "Call #%d (%s) of %s is %s.\n", closed.Seq, closed.Tool, pos[0], closed.Status)
	if closed.Status != recall.ActionAbandoned {
		fmt.Fprintln(out, "The outcome is recorded as a tool turn, so the agent reads it when it next resumes or catches up.")
	}
	return nil
}
