package live

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"sync"
	"time"

	"github.com/taekwondodev/lavagna/internal/conversation"
	"github.com/taekwondodev/lavagna/internal/rex"
	"github.com/taekwondodev/lavagna/internal/round"
)

const (
	maxCallStored     = 6 << 20
	inlineResultBytes = 8 << 10
)

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

type questionArtifact struct {
	Question  round.PhaseQuestion `json:"question"`
	HTML      string              `json:"html,omitempty"`
	Resources []round.File        `json:"resources,omitempty"`
}

func PhaseRound(getenv func(string) string, src io.Reader, dir string, within time.Duration, out, errw io.Writer) int {
	started := time.Now()
	errw = &syncWriter{w: errw}
	caller, c, err := bound(getenv)
	if err != nil {
		return invalid(out, err.Error())
	}
	conversation.Sweep(c, time.Now())
	source, files, errs := input(src, dir)
	if errs != nil {
		return invalid(out, errs...)
	}
	lease, err := conversation.Acquire(c)
	if errors.Is(err, conversation.ErrBusy) {
		return busy(out, c)
	}
	if err != nil {
		return failure(out, err)
	}
	defer lease.Release()
	st, stale, err := lease.Current()
	if err != nil {
		return failure(out, err)
	}
	prior := map[string][]string{}
	for id, q := range st.Ledger.Questions {
		prior[id] = q.After
	}
	phase, errs := round.ParsePhaseKnown(source, prior)
	if errs != nil {
		return invalid(out, errs...)
	}
	if errs = round.AttachPhaseFiles(&phase, files); errs != nil {
		return invalid(out, errs...)
	}
	ledger, errs := st.Ledger.Apply(call(phase))
	if errs != nil {
		return invalid(out, errs...)
	}
	kind := noticeFor(st.Ledger, phase)
	wd, err := os.Getwd()
	if err != nil {
		return failure(out, err)
	}
	if errs = round.RenderPhase(&phase, round.Repository(wd), recap(ledger)); errs != nil {
		return invalid(out, errs...)
	}
	written := map[string][]byte{}
	stored := 0
	for _, q := range phase.Questions {
		if q.Planned {
			continue
		}
		data, err := json.Marshal(questionArtifact{Question: q, HTML: q.HTML, Resources: q.Resources})
		if err != nil {
			return failure(out, err)
		}

		stored += len(data)
		if stored > maxCallStored {
			return invalid(out, "question artifacts exceed the 6 MiB storage bound")
		}
		entry := ledger.Questions[q.ID]
		entry.Bytes = q.Size()
		ledger.Questions[q.ID] = entry
		written[conversation.ArtifactName(q.ID, entry.Version)] = data
	}
	if ledger.Stored() > conversation.PhaseBytes {
		return invalid(out, "the current versions of the phase's questions exceed the 16 MiB phase bound")
	}
	questions, err := present(lease, ledger, phase)
	if err != nil {
		return failure(out, err)
	}

	ln, origin, fresh, err := bind(c, st.Origin)
	if err != nil {
		return failure(out, err)
	}
	defer ln.Close()

	committed := st.Ledger.Artifacts()
	if !stale && len(written) > 0 {
		if err := lease.Prune("question", committed); err != nil {
			return failure(out, err)
		}
	}

	var published []string
	rollback := func() {
		for _, name := range published {
			lease.RemoveArtifact("question", name)
		}
	}
	for name, data := range written {
		var err error
		if stale {
			err = lease.ReplaceArtifact("question", name, data)
		} else {
			err = lease.StoreArtifact("question", name, data)
		}
		if err != nil {
			rollback()
			return failure(out, err)
		}
		published = append(published, name)
	}
	st = st.Step(conversation.CallStarted{Origin: origin, Ledger: ledger})
	if err := lease.Save(st); err != nil {
		rollback()
		return failure(out, err)
	}
	if stale {
		fmt.Fprintln(errw, "lavagna: conversation state from an older lavagna was discarded; the phase restarted empty")
		if err := lease.Purge(); err != nil {
			fmt.Fprintf(errw, "lavagna: cannot delete the old phase data (%v); close removes it\n", err)
		}
	}
	if stale || len(written) > 0 {
		if err := lease.Prune("question", ledger.Artifacts()); err != nil {
			fmt.Fprintf(errw, "lavagna: cannot remove replaced question versions (%v); the next call retries\n", err)
		}
	}

	spec := roundSpec{Origin: origin, ID: st.RoundID(), Call: st.Live, Token: conversation.Secret(16), FrameKey: conversation.Secret(16), Previous: st.Previous, Images: c.Images(), Ledger: st.Ledger, Questions: questions}
	if !st.Ledger.Awaiting() {
		printRoundStatus(errw, st.RoundID(), origin.URL(), fresh || stale, "nessuna domanda aperta")
		return unawaited(out, errw, lease, st, "no-open-question", c.Relay(), ln, spec, fresh)
	}
	srv := newRound(spec)
	h := listen(srv, ln)
	defer h.stop()
	printRoundStatus(errw, st.RoundID(), origin.URL(), fresh || stale, "")
	callCtx, cancelCall := context.WithCancel(context.Background())
	defer cancelCall()
	target := rex.Capture(getenv)
	go reveal(callCtx, getenv, errw, origin.URL(), fresh, srv.seen, target)
	go announce(callCtx, getenv, errw, kind, origin.URL(), target)
	got, ok := await(srv, caller.Deadline(getenv, within), started)
	cancelCall()
	if !ok {
		return unawaited(out, errw, lease, st, "waiting", c.Relay(), ln, spec, false)
	}
	st = st.Step(conversation.BatchAccepted{Batch: got.ledgerBatch()})
	record(errw, lease, st)
	line := got.phaseLine()
	var full bytes.Buffer
	if err := encodeJSON(&full, line); err != nil {
		return failure(out, err)
	}
	encoded := bytes.TrimSuffix(full.Bytes(), []byte("\n"))
	if len(encoded) > maxResultBytes {
		return failure(out, fmt.Errorf("feedback exceeds %d bytes", maxResultBytes))
	}
	if err := retain(lease, got.submission, encoded); err != nil {
		return failure(out, err)
	}
	var response any = line
	if len(encoded) > inlineResultBytes {
		response = deferredSummary(line)
	}
	if result(out, exitOK, response) != exitOK {
		return exitError
	}
	st = st.Step(conversation.BatchReturned{})
	record(errw, lease, st)

	spec.Ledger = st.Ledger
	srv.returned(handOver(errw, c.Relay(), ln, relayed{Round: spec, Submission: got.submission, Session: observe(getenv, caller, c)}))
	return exitOK
}

func printRoundStatus(errw io.Writer, roundID, pageURL string, fresh bool, note string) {
	switch {
	case fresh && note != "":
		fmt.Fprintf(errw, "lavagna · round %s · %s · %s\n", roundID, pageURL, note)
	case fresh:
		fmt.Fprintf(errw, "lavagna · round %s · %s\n", roundID, pageURL)
	case note != "":
		fmt.Fprintf(errw, "lavagna · round %s · %s\n", roundID, note)
	default:
		fmt.Fprintf(errw, "lavagna · round %s\n", roundID)
	}
}

func unawaited(out, errw io.Writer, lease *conversation.Lease, st conversation.State, outcome, relay string, ln net.Listener, spec roundSpec, skipRelay bool) int {
	st = st.Step(conversation.CallPaused{})
	record(errw, lease, st)
	if result(out, exitOK, struct {
		Lavagna string `json:"lavagna"`
		Round   string `json:"round"`
	}{outcome, st.RoundID()}) != exitOK {
		return exitError
	}
	if !skipRelay {
		handOver(errw, relay, ln, relayed{Round: spec, Paused: true})
	}
	return exitOK
}

func await(srv *server, deadline time.Duration, started time.Time) (got batch, ok bool) {
	if deadline <= 0 {
		return <-srv.accepted, true
	}
	timer := time.NewTimer(time.Until(started.Add(early(deadline))))
	defer timer.Stop()
	select {
	case got = <-srv.accepted:
		return got, true
	case <-timer.C:
		if srv.pause() {
			return batch{}, false
		}
		return <-srv.accepted, true
	}
}

func early(deadline time.Duration) time.Duration {
	return deadline - min(15*time.Second, deadline/10)
}

func retain(lease *conversation.Lease, submission string, encoded []byte) error {
	err := lease.StoreArtifact("feedback", submission, encoded)
	if errors.Is(err, fs.ErrExist) {
		err = lease.ReplaceArtifact("feedback", submission, encoded)
	}
	return err
}

func call(phase round.Phase) conversation.Call {
	c := conversation.Call{Phase: phase.Title, PhaseLine: phase.TitleLine}
	for _, e := range phase.Settled {
		c.Settled = append(c.Settled, conversation.Settle{Line: e.Line, ID: e.ID, Option: e.Option, Why: e.Text})
	}
	for _, q := range phase.Questions {
		v := conversation.Version{Line: q.StartLine, ID: q.ID, Title: q.Title, After: q.After, Planned: q.Planned}
		for _, o := range q.Options {
			v.Options = append(v.Options, conversation.Option{ID: o.ID, Label: o.Label})
		}
		c.Questions = append(c.Questions, v)
	}
	for _, e := range phase.Replies {
		c.Replies = append(c.Replies, conversation.Reply{Line: e.Line, ID: e.ID, Text: e.Text})
	}
	return c
}

func recap(l conversation.Ledger) []round.RecapRow {
	rows := []round.RecapRow{}
	for _, d := range l.Decisions {
		rows = append(rows, round.RecapRow{Question: d.Title, Decision: d.Decision, Round: fmt.Sprintf("r%d", d.Round), Why: d.Why, Rejected: d.Rejected, Struck: d.Struck})
	}
	return rows
}

func present(lease *conversation.Lease, l conversation.Ledger, phase round.Phase) ([]round.PhaseQuestion, error) {
	sent := map[string]round.PhaseQuestion{}
	for _, q := range phase.Questions {
		sent[q.ID] = q
	}
	var out []round.PhaseQuestion
	for _, id := range l.Order {
		entry := l.Questions[id]
		if q, ok := sent[id]; ok && !q.Planned {
			out = append(out, q)
			continue
		}
		if entry.Status == conversation.Planned {
			out = append(out, round.PhaseQuestion{ID: id, Title: entry.Title, After: entry.After, Planned: true})
			continue
		}
		b, err := lease.ReadArtifact("question", conversation.ArtifactName(id, entry.Version), maxCallStored)
		if err != nil {
			return nil, fmt.Errorf("question %s: %w", id, err)
		}
		var a questionArtifact
		if err := json.Unmarshal(b, &a); err != nil {
			return nil, fmt.Errorf("question %s: stored version is invalid", id)
		}
		q := a.Question
		q.Title, q.After, q.HTML, q.Resources = entry.Title, entry.After, a.HTML, a.Resources
		out = append(out, q)
	}
	return out, nil
}
