package ui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// forwardMark follows a forwarded actor's name in the actors table, and
// the forward count in the header.
const forwardMark = "⇄"

// noticeForwardWhere answers shift+f where there is no actor.
const noticeForwardWhere = "press shift+f on an actor"

// forwardedActors are the actors with a forward still listening.
func forwardedActors(v substrate.View) map[substrate.Ref]bool {
	out := map[substrate.Ref]bool{}
	for _, f := range v.Forwards {
		if !f.Ended {
			out[f.Actor] = true
		}
	}
	return out
}

// listening counts the forwards still listening.
func listening(fs []substrate.Forward) int {
	n := 0
	for _, f := range fs {
		if !f.Ended {
			n++
		}
	}
	return n
}

// forwardKey handles shift+f: the <Port forward> dialog for the selected
// actor. Read-only mode refuses it before the dialog opens: connecting
// through the router resumes a suspended actor.
func (m *appModel) forwardKey() tea.Cmd {
	if m.screen != screenFloor && !m.onActorsTable() {
		return m.setNotice(noticeForwardWhere, false)
	}
	a, ok := m.selectedActor()
	switch {
	case m.cfg.ReadOnly:
		return m.setNotice("read-only mode", false)
	case !ok:
		return nil
	case !m.fwds.Available():
		return m.setNotice("port forwarding is not available", false)
	}
	ns := m.cfg.SystemNamespace
	if ns == "" {
		ns = "ate-system"
	}
	f := newForwardForm(a.Ref, ns)
	m.form = &f
	return nil
}

// forwardDoneMsg reports the outcome of starting forwards.
type forwardDoneMsg struct {
	actor    substrate.Ref
	forwards []substrate.Forward
	err      error
}

// startForward starts the dialog's forwards in the background. The first
// one asks the cluster for the router client certificate, which can take a
// while: the notice says so until the result replaces it.
func (m *appModel) startForward(f formModel) tea.Cmd {
	mappings, _ := f.mappings()
	actor, address, fwds, ctx := f.target, f.value(forwardAddress), m.fwds, m.ctx
	m.noticeSeq++
	m.floor.SetNotice("starting port forward to "+Clean(actor.String())+"…", false)
	return func() tea.Msg {
		started, err := fwds.Start(ctx, actor, address, mappings)
		return forwardDoneMsg{actor: actor, forwards: started, err: err}
	}
}

func (m appModel) handleForwardDone(msg forwardDoneMsg) (tea.Model, tea.Cmd) {
	m.applyView()
	if msg.err != nil {
		cmd := m.setNotice("port forward to "+Clean(msg.actor.String())+" failed: "+failureReason(msg.err), true)
		return m, cmd
	}
	var parts []string
	for _, f := range msg.forwards {
		parts = append(parts, Clean(f.Addr)+" → "+Clean(f.Target()))
	}
	cmd := m.setNotice("forwarding "+strings.Join(parts, ", ")+"; :pf lists port forwards", false)
	return m, cmd
}

// stopForward handles ctrl+d on the port forwards table: the highlighted
// forward stops at once. It is kates's own listener, not a cluster object,
// so nothing is asked first.
func (m *appModel) stopForward() tea.Cmd {
	r, ok := m.table.selectedRow()
	if !ok {
		return nil
	}
	id, _ := strconv.Atoi(r.key)
	f, ok := m.fwds.Stop(id)
	m.applyView()
	if !ok {
		return nil
	}
	return m.setNotice("stopped port forward "+Clean(f.Addr)+" → "+Clean(f.Target()), false)
}

// forwardRows lists the port forwards: the actor, the local address, the
// actor port, connections open and in all, the bytes each way and whether
// it still listens or why it stopped.
func forwardRows(v substrate.View) ([]string, []tableRow) {
	var rows []tableRow
	for _, f := range v.Forwards {
		status := "Listening"
		switch {
		case f.Ended && f.Err != "":
			status = "Stopped: " + Clean(f.Err)
		case f.Ended:
			status = "Stopped"
		case f.Stats.LastErr != "":
			status = "Listening; last error: " + Clean(f.Stats.LastErr)
		}
		rows = append(rows, tableRow{key: strconv.Itoa(f.ID), ref: f.Actor, cells: []string{
			Clean(f.Actor.Name), Clean(f.Actor.Atespace), Clean(f.Addr), strconv.Itoa(f.Remote),
			fmt.Sprintf("%d/%d", f.Stats.Active, f.Stats.Total),
			formatBytes(f.Stats.BytesIn), formatBytes(f.Stats.BytesOut),
			status, age(v.Taken, f.Started),
		}})
	}
	return []string{"ACTOR", "ATESPACE", "ADDRESS", "PORT", "CONNS", "IN", "OUT", "STATUS", "AGE"}, rows
}

// formatBytes is a byte count as formatMem draws it, "0" for none.
func formatBytes(n int64) string {
	if n == 0 {
		return "0"
	}
	return formatMem(n)
}

// actorForwards are the listening forwards of a, for the Floor's summary:
// "⇄ 127.0.0.1:8000".
func actorForwards(v substrate.View, a substrate.Ref) string {
	var addrs []string
	for _, f := range v.Forwards {
		if f.Actor == a && !f.Ended {
			addrs = append(addrs, Clean(f.Addr))
		}
	}
	if len(addrs) == 0 {
		return ""
	}
	return forwardMark + " " + strings.Join(addrs, ",")
}
