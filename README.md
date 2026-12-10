<div align="center">

<h1>kates</h1>

<p><strong>A live, keyboard-driven terminal UI for Agent Substrate.</strong></p>

<p>
<img alt="Go 1.27" src="https://img.shields.io/badge/Go-1.27-00ADD8?style=flat-square&logo=go">
<img alt="Agent Substrate v1.0.1" src="https://img.shields.io/badge/Agent%20Substrate-v1.0.1-6f42c1?style=flat-square">
<img alt="platform: macOS | Linux" src="https://img.shields.io/badge/platform-macOS%20%7C%20Linux-555555?style=flat-square">
<img alt="TUI: Bubble Tea v2" src="https://img.shields.io/badge/TUI-Bubble%20Tea%20v2-ff5f87?style=flat-square">
<img alt="status: alpha" src="https://img.shields.io/badge/status-alpha-orange?style=flat-square">
</p>

<p>
<a href="#quick-start">Quick start</a> ·
<a href="#tour">Tour</a> ·
<a href="#installation">Installation</a> ·
<a href="#connecting-to-a-cluster">Connecting</a> ·
<a href="#key-reference">Keys</a> ·
<a href="#kates-doctor">Doctor</a> ·
<a href="#troubleshooting">Troubleshooting</a> ·
<a href="#faq">FAQ</a>
</p>

<img src="docs/images/pulse.png" alt="The kates Pulse: a seven-row header with context, identity, atespace shortcuts and key hints, then panels of actor and worker counts with sparklines, capacity, actors by atespace and by template, the busiest workers, and a feed of recent changes" width="100%">

<p><em>The Pulse in a 140×40 terminal, five minutes into a session against the built-in demo cluster.</em></p>

</div>

## What is kates?

`kubectl ate` answers one question per command with a static table. Operating
a Substrate cluster means asking many questions in a row: which actors are
running, where they sit, what just changed, and then acting on one of them.
kates puts all of that on one screen that refreshes by itself. It is in the
spirit of k9s, built for Substrate operators.

kates acts as the identity you give it and shows what that identity may see.
If a call fails or is denied, the part of the screen it feeds says so, with
the reason, and the header's status tells an unreachable server
(`disconnected`) from a denied identity (`access denied`), a rejected token
and a server of another version; kates never passes stale data off as
current, and nothing that discards actor state happens on a single keypress.

## Why kates

Two things come first:

- **See what is happening at a glance.** The home screen, the Pulse, is a
  dashboard: how many actors are in each state and how that has moved,
  worker capacity and load, where the actors are, and a feed of what just
  changed. `:floor` draws every worker as a box with its actors inside.
  State is shown by glyph, word and colour.
- **Suspend actors quickly.** Select an actor, press `ctrl+s`, confirm with
  `y`. Mark several and suspend them together.

kates does not replace `kubectl ate`; it covers the interactive part of the
job. Row by row:

| | `kubectl ate` | kates |
|---|---|---|
| Live view | A snapshot per command; run it again to see changes | Refreshes every 2 s, every 500 ms while actors change state |
| Trends and recent changes | Not available: each command is a snapshot | The Pulse graphs counts and load and lists every change since kates started |
| Placement at a glance | Read the worker column of a table | Every worker drawn as a box with its actors inside, unplaced actors on a shelf |
| Suspend one actor | Type the command and the actor's name | `ctrl+s`, then `y` in a confirmation dialog |
| Bulk suspend | One command per actor, or a shell loop | Mark with `space`, then `ctrl+s` and `y`; hidden marks are never acted on |
| Logs | A separate command, a separate screen | `l`: full screen in the same frame, following the actor as it moves; `esc` returns to where you were |
| Inspect and edit an actor | `get -o yaml`, then a separate update command | `y` for its YAML, `e` to edit it in your editor |
| Read-only mode | Not available | `--readonly` disables every mutating key |
| Health check of your access | Try commands one by one | `kates doctor` checks the connection, identity and each read |
| Scripting and JSON output | **Yes**: machine-readable output, fits pipelines | No: kates is interactive only, there is no `-o json` |
| Admin key commands | **Yes** | No |
| Scale a pool | `kubectl scale workerpool …`, and annotate pods by hand to choose which go | `+`, `-` or `=` on a pool, the count in a dialog; lowering it removes only empty workers, named in the dialog, after you type the pool's name |
| Resize a pool's workers | `kubectl edit workerpool …` | `e` on a pool: CPU and memory requests and limits in a dialog, with the rollout it causes spelled out, then the pool's name |
| Delete a worker | Annotate the pod, then `kubectl scale workerpool …` down by one | `ctrl+d` on an empty worker, type its name, `enter`; refused while it holds an actor |
| Create and delete actors, templates, atespaces, tags | **Yes** | `n` on the table opens a form (a template opens in your editor); `ctrl+d` on a row, type its name, `enter` |
| Publish a tag | `update tag --scope published` | `e` on the tag, `y` |

## Features

- **Pulse**: the home screen, a dashboard in the manner of k9s's Pulses:
  actor and worker counts with sparklines, capacity and live CPU and memory,
  actors by atespace and by template, the busiest workers, and a feed of
  recent changes. `enter` on any panel drills down to the matching table.
- **Floor** (`:floor`): workers as boxes with their actors inside, unplaced actors on a
  shelf. Density adapts to the terminal: glyph and name, glyph only, or a
  count per state when even glyphs do not fit.
- **k9s-style frame**: a seven-row header with the facts that matter (context,
  identity, atespace, versions, counts, status), numbered atespace shortcuts,
  key hints as `<key> Label` columns and the logo; one bordered panel titled
  `view(scope)[count]`; breadcrumbs underneath. It collapses to a one-line
  header on small terminals.
- **Live refresh**: every 2 s by default, every 500 ms while any actor is
  changing state, worker metrics every 10 s. Each part of the screen shows
  its own staleness.
- **One-key actions with safe confirmations**: `ctrl+s` suspend (`y` to
  confirm in a dialog), `r` resume, `v` revert (type the actor's name to
  confirm).
- **Bulk suspend**: mark actors with `space`, then `ctrl+s` suspends the
  marked actors you can see, and the dialog says how many marked actors it
  leaves out.
- **YAML and logs views, k9s style**: `y` shows the selected actor,
  template, worker or atespace as YAML, `l` follows a running actor's logs,
  both full screen in the same frame; `esc` returns to exactly where you
  were. The logs view has k9s's keys (autoscroll, wrap, timestamps, full
  screen, mark, copy, clear, save, time ranges) and colours each line: time,
  container, level, and JSON and logfmt fields.
- **Edit an actor in your editor**: `e` opens the actor's YAML in `$VISUAL`
  or `$EDITOR` and sends your changes back when you save and quit.
- **Actor, template, worker and atespace tables**: state, worker and
  template per actor; image and actor count per template; allocation,
  capacity and live usage per worker; actor counts per atespace.
- **Pools: scaling and resizing**: `o` lists the WorkerPools workers come
  from, with their desired and ready replicas, each worker's CPU and memory
  requests and limits, and the Substrate workers and actors on each; `+`,
  `-` and `=` set a pool's replica count up or down, removing only workers
  known to hold no actor; `e` changes the CPU and memory of every worker of
  a pool; `ctrl+d` deletes one chosen empty worker.
- **Create and delete, one pattern**: `n` on the actors, templates,
  atespaces or tags table creates one (a form, or for a template your
  editor on a starter manifest); `ctrl+d` on a row deletes it after you type
  its name. Each says what the server will do, and kates refuses what it can
  see would fail: a template still in use, an atespace that is not empty.
- **Tags** (`g`): the snapshot tags of the scope, whether each is published,
  the actor it was taken from; `e` publishes or unpublishes one.
- **Egress and access policies**: `x` on an actor shows its egress policy,
  `x` on an atespace its access policy, `:access` the global one, each full
  screen; `e` edits one in your editor, `n` creates one, `ctrl+d` deletes
  one after you type the actor's or atespace's name.
- **Port forwards**: `shift+f` on an actor forwards local ports to it, as
  `kubectl ate proxy actor` does, in the background until you stop it on
  `:pf` or quit; forwarded actors are marked `⇄`.
- **Suspend modes, log sources, preview**: the suspend dialog chooses
  `async` or `sync` (`m`); the logs view picks the source and the container
  (`shift+s`, `shift+n`); `--preview` allows the server's preview features.
- **Command bar, filter and digits**: `:` jumps between screens and
  atespaces as in k9s, with the completion shown dimmed as you type,
  aliases (`:a`, `:w`, `:pu`) and an atespace argument (`:actors support`);
  `/` filters the current screen, `0`–`9` switch the atespace scope.
- **Read-only mode**: `--readonly` turns off every mutating key, and the
  client kates talks to the cluster through refuses those calls too.
- **Demo mode**: `--demo` runs the full UI against a built-in simulated
  cluster where actors change state over time. No cluster needed.
- **Doctor**: `kates doctor` checks the connection, the identity and what it
  can read, then exits.

## Quick start

```sh
make build
./bin/kates --demo
```

A 60-second tour of the demo:

1. kates opens on the Pulse. Watch the sparklines and the recent changes
   feed fill as the demo's actors change state; `tab` or the arrow keys move
   between panels, and `enter` on the `crashed` row lists the crashed actors.
   `esc` comes back.
2. Type `:floor` and `enter` for the Floor. Use the arrow keys (or `h`, `j`,
   `k`) to move around it. Select a running actor and press `ctrl+s`; a `<Suspend>` dialog asks
   `Suspend research/builder-0? [y/N]`. Press `y`. The notice row says
   `suspending research/builder-0…` at once; the actor turns `◐ SUSPENDING`
   and lands on the `parked` shelf a moment later.
3. Select it on the shelf and press `r`. It comes back to a worker.
4. Press `space` on two or three running actors to mark them, then `ctrl+s`
   and `y` to suspend them together. `esc` clears marks.
5. Press `y` for the selected actor's YAML (`↑` `↓` and `pgup`/`pgdn`
   scroll it), then `esc`. On a running actor, `l` shows its logs; `w` wraps
   long lines, `t` shows times, `↑` holds the view and `s` follows again,
   `esc` goes back.
6. Press `e` to edit the actor in your editor; save a changed
   `actor_template.name` and quit, and the notice says `updated <actor>`.
7. Press `w` for the worker table, `t` for templates, `s` for atespaces,
   `o` for pools and `a` for actors; `p` returns to the Pulse. Press `2` to scope everything to the second atespace in
   the header (`support` in the demo), `0` to go back to all.
8. Press `o`, then `+` on `pool-a`, and `enter` in the `<Scale pool>`
   dialog. The notice says `scaled ate-system/pool-a 3 → 4`; `w` shows
   `pool-a-3` as `UNAVAILABLE`, and `ACTIVE` a few seconds later.
9. With `pool-a-3` selected in the worker table, press `ctrl+d`, type
   `pool-a-3` and `enter`. The notice says `deleting pool-a-3;
   ate-system/pool-a 4 → 3`; the worker turns `DRAINING` and is gone a few
   seconds later. `ctrl+d` on `pool-a-0` says `pool-a-0 has 4 actors;
   suspend or move them first (enter lists them)`.
10. Press `o`, then `e` on `pool-a`: the `<Resources>` dialog shows each
    worker's CPU and memory. Press `tab` and `ctrl+u`, type `12` for the CPU
    limit, press `enter`, type `pool-a` and `enter`; the pool table shows
    `4/12`, and the demo replaces its workers one at a time.
11. Press `/` and type part of a name to filter; `esc` in the input clears it.
12. `?` shows every key. `q` quits.

Connecting to a real cluster for the first time? Add `--debug-log <file>`
(for example `kates --debug-log /tmp/kates.log`) to keep what the Kubernetes
and gRPC client libraries report; see [Connecting to a cluster](#connecting-to-a-cluster).

## Tour

Every screenshot below is generated from the demo cluster by
`make screenshots` (see [Development](#development)).

### Pulse

![The Pulse: actor and worker counts with sparklines, capacity, actors by atespace and by template, the busiest workers and a feed of recent changes](docs/images/pulse.png)

The home screen, modelled on k9s's Pulses. Seven panels, three to a row on a
wide terminal, two or one on narrower ones:

- **actors**: how many are `running`, `suspended` and `crashed`, each with a
  sparkline of its count; `resuming`, `suspending`, `reverting` and
  `deleting` get a row while any actor is in that state.
- **workers**: how many are active, draining and unavailable, and, dimmed
  under them when WorkerPools can be read, how many pools there are and how
  many of their desired replicas are ready (`pools 1 · 3/3 ready`).
- **capacity**: actor slots allocated over the total across workers, as a
  bar, and live CPU and memory use as a percentage of all workers' capacity,
  with sparklines. Without the metrics API they read `—` and
  `metrics unavailable`, as the worker table's usage column does.
- **actors by atespace** and **actors by template**: the largest first, with
  bars, ending in `… N more` when the panel is full.
- **busiest workers**: ranked by live CPU use, or by allocated actors over
  capacity when metrics are unavailable; the title says which
  (`busiest workers · cpu` or `busiest workers · actors`).
- **recent changes**: newest first, with an age that keeps counting between
  refreshes: state changes (`RUNNING → ○ SUSPENDED`, with the worker a
  resumed actor landed on), crashes with their message, new and removed
  actors, and actors moved to another worker.

Substrate keeps no history, so the graphs and the feed start empty and fill
from the moment kates starts: the first refresh is the baseline, and the
feed reads `no changes since kates started (HH:MM)` until something changes.
kates keeps the last 120 samples of each graph and the last 200 changes in
memory, and starts again when the atespace scope changes. When actors or
workers cannot be listed, the panels that need them say so, with the same
wording as the tables; the others keep working.

The focused panel has a heavy border. Keys: `tab` / `shift+tab` or the
arrows (and `h` `j` `k`) move between panels and, in the actors, list and
changes panels, between rows; `enter` drills down as k9s does: a state row
opens the actor table filtered to that state, an atespace row scopes to it
and lists its actors, a template or worker row lists its actors, a change
selects its actor in the actor table (or says it is gone), and the workers
and capacity panels open the worker table. `/` filters the lists and the
feed. The actor keys (`ctrl+s`, `r`, `v`, `space`, `e`, `l`, `y`) are dimmed
and answer `pick an actor first: press a`. `p` or `:pulse` comes back here
from anywhere.

### Floor

![The Floor: worker boxes with actors inside, the crashed and parked shelf, and the summary line of the selected actor](docs/images/floor.png)

`:floor` opens it. Workers are boxes titled `<pool> / <pod> · <worker state>`,
sorted by pool and pod; the first line of each is what the scheduler has
allocated against capacity (actor slots, CPU, memory), and the actors placed
on it follow, sorted by atespace and name. Below the boxes, the shelf holds
`crashed` actors and `parked` (suspended) ones, and the last line summarises
the selected actor: `atespace/name`, state, template, where it runs (or its
crash reason) and its age. The bars fill one cell for any use at all, and
fill completely only at full capacity.

The shelf takes at most about a third of the panel. When a shelf row has too
many actors to draw, it collapses to a count per state, such as
`parked   ○ 403 — enter to list`. A worker box with more actors than fit is
drawn the same way, as a count per state (`● 212  ◐ 3`). Such a count is one
stop for the arrow keys and is highlighted while selected; the summary line
then describes the group (`▸ 403 parked actors — press enter to list`), not
any one actor in it. The actor keys (`ctrl+s`, `r`, `v`, `space`, `l`, `y`,
`e`) are disabled there and answer `403 actors here; press enter to list and pick
one`; `enter` opens the actor table listing just those actors, where you pick
one. Worker boxes narrow to sit side by side before any is cut off, and the
summary line is always drawn. A selection that would fall on something not
drawn (a box cut off at the bottom) moves to the first drawn actor. When no
actor is drawn at all, nothing is selected, the action keys do nothing, and
the summary line reads `no actor fits here — enlarge the terminal, or :actors
to list`.

Keys: arrows or `h` `j` `k` to move, `enter` to open the actor table,
`ctrl+s` `r` `v` to act, `space` to mark, `y` for YAML, `l` for logs, `e` to
edit.

### Suspend dialog

![A Suspend dialog centred over the Floor asking "Suspend research/builder-0? [y/N]"](docs/images/suspend-confirm.png)

Suspend asks first, in a dialog drawn over the screen. Dialogs, the summary
line and action notices name the actor as `atespace/name`, so two actors of
the same name in different atespaces cannot be confused. While the dialog is
open it takes every key except `ctrl+c`; if its actor disappears from the
cluster, the dialog closes and says `<atespace>/<name> is gone`.

Below the question the dialog shows the two modes of `kubectl ate suspend
actor --mode`, the chosen one marked, in the plugin's words: `async` (the
default) returns once the snapshot is on the worker's node and uploads it in
the background; `sync` returns once the snapshot is in object storage. `m`
(or `tab`) switches between them; a bulk suspend uses the chosen mode for
every actor.

Keys: `y` to confirm; `m` to switch the mode; `n`, `enter` or `esc` to cancel.

### Actor table

![The actor table: every actor with its atespace, state, worker, template and age](docs/images/actors.png)

`enter` on the Floor, `a` or `:actors` opens the actor table, with the
selected Floor actor still selected when it comes from the Floor. It uses
the panel's full width. The
`ATESPACE` column appears when the scope is all atespaces. `TPL-VER` is the
current version of the actor's template (`—` when the template is not in the
listing, for example because it was deleted or cannot be read). An actor
records only its template's name, so this is the version the actor will use
on its next resume; a running actor resumed before the template changed is
still on the older one.

Keys: `↑` `↓` to move, `y` for the highlighted actor's YAML, `l` for its
logs, `e` to edit it, `ctrl+s` `r` `v` `space` as on the Floor, `esc` to go
back.

### YAML view

![The YAML view: the panel titled yaml(research/builder-0) showing the actor's record](docs/images/yaml.png)

`y` shows the selected actor (on the Floor), or the highlighted actor,
template, worker or atespace row (on a table), as YAML, in the same panel:
the title reads `yaml(<atespace>/<name>)`. It says `loading…` until the
record arrives, or why it could not be read. An actor's YAML is fetched
again when a refresh shows its state, worker, template or snapshot count
changed, or after you act on it, and keeps your scroll position. A record
longer than the panel ends with `… N more lines`. `esc` returns to the
screen and selection you came from.

Keys: `↑` `↓` / `k` `j` to scroll a line, `pgup`/`pgdn` a page, `e` to edit
(actors only), `esc` to go back.

### Logs

![The logs view of support/frontend-0: the indicator bar, then log lines with the main and sidecar-1 containers in two colours, INFO, WARN, ERROR, DEBUG and TRACE coloured, error lines tinted red, and JSON and logfmt fields coloured](docs/images/logs.png)

`l` on a running actor shows its log, followed live, full screen in the same
panel, as k9s's log view does. The first row is the indicator bar,
`Autoscroll:On  FullScreen:Off  Timestamps:Off  Wrap:Off`; the title names
the source, the container (`-c`), the time range, and `ended` once the
stream ends. The lines in these screenshots are the demo's, delivered at a
fixed time, so the images are the same on every run.

Each line starts with its container in a colour of its own, which stays the
same for that name (lifecycle events come from no container and have none),
then the text in k9s's light blue. kates colours what it recognises:

- **Levels**: `TRACE` `DEBUG` `INFO` `WARN`/`WARNING` `ERROR`/`ERR` `FATAL`
  as a word in plain text, `level=…` (or `lvl=`, `severity=`) in logfmt, and
  `"level":"…"` in JSON. The level is bold in its colour, and an error or
  fatal line is tinted red, a warning yellow, a debug or trace line grey.
- **JSON** lines: keys, strings, numbers and `true`/`false`/`null` each in
  their own colour, punctuation dimmed.
- **logfmt** pairs anywhere in a line: the key, `=` dimmed, quoted values
  and numbers coloured.
- kates's own lines keep theirs: `log stream ended: …` in red, `— stream
  restarted —` dimmed, and a mark (`m`) as an orange rule with its time.

With `NO_COLOR` set none of this colours anything.

![The same logs view with Wrap:On and Timestamps:On: each line starts with its time, and the long lines continue on rows indented under the text](docs/images/logs-wrap.png)

`w` wraps long lines at the panel's width; continuation rows start under
the text, after the time and container. Unwrapped (the default, as in k9s)
a long line ends in `…`, and `←` `→` (`h` `l`) scroll the text sideways, 8
cells at a time. `t` adds the time column (`15:04:05.000`), `f` makes the
view take the whole terminal, leaving only the notice row under it.

Autoscroll keeps the newest line at the bottom. Scrolling up turns it off
and holds the view, however many lines arrive; `s`, `G`, `end` or `0`, or
scrolling back down to the newest line, turn it on again. `1`, `g` or
`home` go to the oldest line kept (2000 at most). `2` to `6` restart the
stream from the last 1, 5, 15 or 30 minutes or the last hour (`kubectl
logs --since`), and `0` goes back to the usual tail.

`m` marks the end of the log with a rule and the time, `shift+c` clears the
view (the stream goes on), `c` copies the lines to your clipboard with
OSC 52 (in terminals that support it), and `ctrl+s` saves them to
`$TMPDIR/kates-logs/<atespace>-<actor>-<time>.log` (directory mode 0700,
file mode 0600, plain text with full RFC 3339 times) and shows the path in
the notice row. Copying and saving touch only your machine, so they work
with `--readonly`.

`shift+s` steps through the sources of `kubectl ate logs actor --source`:
`all` (the default), `containers` (container output, no lifecycle events)
and `lifecycle` (only the actor's lifecycle events). `shift+n` steps through
the containers, as `-c` picks one: every container (the default), each
container of the actor's template, then `_sandbox` for the runsc
diagnostics, which are otherwise hidden. Lifecycle events come from no
container, so choosing `lifecycle` drops the container and `shift+n` is
refused under it, as the plugin refuses `--source=lifecycle` with
`--container`. Each change restarts the stream; the title shows both,
`logs(support/frontend-0) · source containers · -c main`.

In the logs view the digits pick time ranges, not atespaces. See the [logs
view keys](#key-reference) for the full list.

### Editing an actor

`e` on an actor (on the Floor, in the actor table, or in its YAML view)
fetches its current YAML, writes it to a new private temporary file (mode
0600, `.yaml`), and hands the terminal to your editor: `$VISUAL`, else
`$EDITOR`, else `vi`. The variable may carry arguments, such as `code -w`
(the editor must wait until you close the file). When the editor exits, kates
deletes the file and comes back:

- If the editor failed or you changed nothing, the notice says
  `edit cancelled: no changes` and nothing is sent.
- Otherwise kates sends the edited actor with `UpdateActor` and says
  `updated <atespace>/<name>`, or shows the server's reason in red until the
  next key. The server applies changes on the actor's next resume.
- The YAML's `metadata.version` and `metadata.uid` are preconditions: if the
  actor changed while you were editing, the update is refused with
  `<atespace>/<name> changed since the last refresh; try again`. Edit again
  to start from the current record.
- Changing `metadata.name` or `metadata.atespace` is refused before anything
  is sent (`cannot rename or move an actor`), as is YAML that does not parse
  (the message names the line).

Only actors can be edited: Substrate v1 has no update call for templates, so
`e` on a template says `templates cannot be edited: Substrate v1 has no
update call for them`, and on a worker or atespace `only actors can be
edited`. `--readonly` disables `e`.

### Workers

![The worker table: allocation over capacity and live usage for each worker](docs/images/workers.png)

`:workers` (or `:ws`) lists every worker. `ACTORS`, `CPU` and `MEM` are
allocated over capacity, from ate-api; `USAGE` is the worker pod's live CPU
and memory from the Kubernetes metrics API, or `—` when it is not available.

Keys: `enter` for the actor table limited to that worker, `y` for its YAML,
`ctrl+d` to delete an empty worker (see [Deleting a worker](#deleting-a-worker)),
`esc` to go back. `+` and `-` say `press o for pools to scale one` (see
[Scaling a pool](#scaling-a-pool)).

### Pools

![The pool table: pool-a in ate-system with its desired and ready replicas, workers, actors, CPU and memory request/limit, sandbox class, image and age](docs/images/pools.png)

A worker is never created on its own in Substrate: it is a pod of a
**WorkerPool** (`ate.dev/v1`), a Kubernetes resource whose `spec.replicas`
says how many worker pods to run. Each pod registers itself with ate-api as
a worker, first `UNAVAILABLE`, then `ACTIVE`. `o` (or `:pools`, `:wp`)
lists the pools: `DESIRED` is `spec.replicas`, `READY` the ready pods over
the desired count, `WORKERS` the Substrate workers registered for the pool
(active over total), `ACTORS` the actors placed on them, `CPU` and `MEM`
each worker pod's request and limit (`4/8`, `16Gi/32Gi`, from
`spec.template.resources`, exactly as the WorkerPool stores them; `—` for a
side that is not set, and `—` alone when neither is), then the sandbox
class, the worker image and the age.

Pools come from the Kubernetes API, read with your kubeconfig identity, not
from ate-api. kates lists them in every namespace, or, if that is
forbidden, in the Substrate system namespace (`ate-system`, or
`ATE_NAMESPACE`) and each namespace a worker runs in. They are read every
10 s and at once after you scale or resize a pool or delete a worker. If they cannot be read, the table
says why (for example `pools unavailable: the WorkerPool resource
(workerpools.ate.dev) is not installed`) and nothing else is affected.

Keys: `enter` for the worker table limited to that pool, `y` for the
WorkerPool's YAML (without `managedFields`), `+`, `-` and `=` to scale it
(see [Scaling a pool](#scaling-a-pool)), `e` to change its workers' CPU and
memory (see [Resizing a pool's workers](#resizing-a-pools-workers)), `esc`
to go back. `e` in the pool's YAML view opens the same dialog.

### Scaling a pool

![The Scale pool dialog over the pool table: ate-system/pool-a from 5 to 3, two workers to be removed, the two empty workers' pods named, and the pool name asked for](docs/images/scale-pool.png)

On a pool, `+` opens the `<Scale pool>` dialog with one more worker than
the pool's desired count, `-` with one fewer (never below 0), and `=` with
the current count. The dialog names the pool as `namespace/name`, shows
`Replicas: [5]` and the change, `5 → 3`, and says what it means: `2
workers will be added`, `2 workers will be removed` or `no change`. Type
the count (0 to 1000), or change it by one with `↑` `↓`. `esc` cancels;
`enter` with no change does nothing. Like every dialog it takes every key
except `ctrl+c`. On the Pulse, the Floor and the other tables `+`, `-` and
`=` only say `press o and select a pool to scale it` (`press o for pools to
scale one` on the worker table), and in read-only mode `read-only mode`.

**Scaling up.** An increase of 10 or fewer is sent on `enter`. A larger one
asks you to type the pool's name first, as a decrease does. The notice row
says `scaling ate-system/pool-a 3 → 4…`, then `scaled ate-system/pool-a 3
→ 4`; the new workers show up in the worker table once their pods have
registered, `UNAVAILABLE` at first and `ACTIVE` when ready.

**Scaling down removes only empty workers.** The same rule as deleting a
worker applies to every worker a decrease removes: it must hold no actor,
counted as the larger of the worker's reported allocation and the actors
placed on it. A decrease of 2 needs at least 2 such workers, and is refused
otherwise: `ate-system/pool-a has 1 empty worker; removing 2 needs 2
(suspend actors first)`. It is refused too when actors, workers or pools
cannot be read or are stale (`cannot confirm the workers of
ate-system/pool-a are empty: actors unavailable`). Only registered workers
that are not draining can be checked: a pod that has not registered yet
cannot be seen, so it never counts as empty, and the dialog says so when
the pool has fewer such workers than it desires (`4 of 5 desired workers
are registered and not draining; …`).

The dialog lists the pods it will remove: `Removing: pool-a-4-edwcy,
pool-a-3-lua1k`. It picks empty workers that are not yet `ACTIVE` first,
then by pod name, the last first, so the choice is the same every time.
`enter` then asks for the pool's name: type it exactly and press `enter`;
a wrong name clears what you typed and sends nothing. kates then lists
workers and actors in every atespace once more and refuses, changing
nothing, if any chosen worker is gone, changed, or now holds an actor
(`pool-a-3 has 1 actor now; nothing was changed (suspend actors first)`).
The notice says `scaling ate-system/pool-a 5 → 3; removing
pool-a-4-edwcy, pool-a-3-lua1k`; those workers turn `DRAINING` and
disappear once their pods have stopped (a worker pod may take up to an hour
to stop).

If the pool's desired count changed since kates last read it, nothing is
changed and the notice says `ate-system/pool-a changed since the last
refresh; try again`. See [Actions and safety](#actions-and-safety) for what
scaling does to the cluster and its limits.

### Resizing a pool's workers

![The Resources dialog over the pool table: CPU and memory request and limit of ate-system/pool-a, one change shown as old → new, the rollout it causes, the actors on the workers, and the pool name asked for](docs/images/pool-resources.png)

`e` on a pool opens the `<Resources>` dialog: the CPU request, CPU limit,
memory request and memory limit of each worker pod, in a small grid, filled
in with the pool's current values (empty when unset). `tab`, `shift+tab`,
`↑` and `↓` move between the fields; typing edits the focused one, and
`ctrl+u` clears it. An empty field means unset. Each changed field is shown
as `CPU limit: 8 → 12` (`unset` for an empty side).

Values are Kubernetes quantities: a plain or decimal number with an
optional suffix, `m` `k` `M` `G` `T` or `Ki` `Mi` `Gi` `Ti`. For CPU, `500m`
is half a core and `2` or `1.5` are cores; for memory, `512Mi` and `8Gi`
are binary units, `8G` decimal ones. kates refuses, in the dialog and
before anything is sent, a value that is not a quantity, one that is not
more than 0, and a request above its limit (`CPU request 9 is more than its
limit 8`); the Kubernetes client parses the values again before the call.
With nothing changed, `enter` does nothing.

The dialog says what the change does, with the pool's own numbers: `All 5
workers in this pool will be replaced, about 1 at a time.` and that
draining does not suspend actors: each worker sends its actors `SIGTERM`,
stops them after 30 minutes and is gone within 60, and actors still on it
then become `CRASHED`. It also says how many actors are on the pool's
workers now (`11 actors are running on these workers.`), or that it cannot
tell. To keep them, suspend them first. `enter` asks for the pool's name;
type it exactly and press `enter`. The notice says `resources updated on
ate-system/pool-a; workers are being replaced`, and the pool table shows
the new values at once.

If the pool's values changed since kates last read it, nothing is changed
(`ate-system/pool-a changed since the last refresh; try again`). If the API
server refuses the values, the notice shows its reason. See
[Actions and safety](#actions-and-safety) for what resizing does to the
cluster.

### Deleting a worker

![The Delete worker dialog over the worker table: delete a worker pod of pool ate-system/pool-a, workers 4 → 3, type the pod name to confirm](docs/images/delete-worker.png)

`ctrl+d` on a worker in the worker table deletes that one worker and
shrinks its pool by one. It is offered nowhere else: on the Pulse, the
Floor and the other tables it only says `press w and select a worker to
delete it`, and there is no bulk delete.

It is refused while the worker holds any actor, counted as the larger of
the worker's reported allocation and the actors placed on it:
`pool-a-0 has 4 actors; suspend or move them first (enter lists them)`.
If actors cannot be read (denied, stale, or the connection is down) it is
refused too: `cannot confirm pool-a-0 is empty: actors unavailable`. It is
also refused when pools cannot be read or the worker's pool is not among
them (`cannot delete pool-a-3: pools unavailable: …`), and in read-only
mode.

The `<Delete worker>` dialog names the worker's pod, the pool as
`namespace/name` and the change in workers (`4 → 3`), and says what
happens: `The pod is removed and the pool shrinks by one. This cannot be
undone from kates.` Type the pod's name exactly, as the dialog shows
it, and press `enter`; a wrong name clears what you typed and
sends nothing, `esc` cancels. Like every dialog it takes every key except
`ctrl+c`.

After you confirm, kates lists workers and actors in every atespace once
more and refuses if an actor has been placed on the worker in the meantime.
Then the notice row says `deleting pool-a-3…`, and `deleting pool-a-3;
ate-system/pool-a 4 → 3` once Kubernetes accepted it, or why it failed.
The worker turns `DRAINING` and disappears at a later refresh, when its
pod has terminated (a worker pod may take up to an hour to stop). See
[Actions and safety](#actions-and-safety) for what this does to the
cluster and its limits.

### Templates

![The template table: name, atespace, first image, actor count and age of each actor template](docs/images/templates.png)

`t` (or `:templates`, `:template`, `:tpl`) lists the actor templates in the
current scope. `VERSION` is the template's revision, which rises each time
it changes. `IMAGE` is the first container's image, its digest cut to 12
digits, with `+N` when the template has more containers; `ACTORS` counts the
actors in the current view made from the template. Templates are read every
10 s and at once when the scope changes; if they cannot be listed, the table
says why and nothing else is affected.

Keys: `enter` for the actor table limited to that template, `y` for its
YAML, `n` for a new template in your editor, `ctrl+d` to delete it, `esc`
to go back (see [Creating and deleting](#creating-and-deleting)).
Templates cannot be edited in Substrate v1.

### Atespaces

![The atespace table: research and support with their actor counts and ages](docs/images/atespaces.png)

`s` (or `:atespaces`, `:ns`) lists atespaces with their actor counts and
ages.

Keys: `enter` scopes every screen to that atespace and returns to the Pulse
(or the Floor, when the table was opened from there);
`y` shows its YAML;
`n` creates an atespace and `ctrl+d` deletes an empty one;
`0` returns to all atespaces; `1`–`9` pick an atespace by its number in the
header.

### Tags

![The tag table: scanner-base, archive-nightly and summarizer-v1 with their atespace, scope, state, source actor, snapshot and age](docs/images/tags.png)

`g` (or `:tags`, `:tag`, `:tg`, and `:tags <atespace>`) lists the tags in
the current scope, as `kubectl ate get tags` does. A tag is an atespace's
stable name for one snapshot: its own copy of the snapshot a suspended
actor held when the tag was made, so suspending or deleting that actor later
does not touch it. `SCOPE` is `atespace` (actors of its own atespace may
start from it) or `published` (actors of any atespace may); `STATE` is
`Ready` once the copy is complete and `Pending` until then; `SOURCE` is the
actor it was taken from; `SNAPSHOT` is the copy's URI, shortened. Tags are
read every 10 s and at once when the scope changes; if they cannot be
listed, the table says why and nothing else is affected. The Pulse counts
them in the title of its actors panel: `actors · tags 3 · 1 published`.

Keys: `y` for its YAML, `n` for a new tag, `e` to publish or unpublish it,
`ctrl+d` to delete it, `esc` to go back.

`e` asks `Publish support/archive-nightly? Actors in any atespace may then
be created from it; it stays addressed through support. [y/N]` (or the
`<Unpublish tag>` question for a published tag) and sends what `kubectl ate
update tag --scope` sends: the tag as read, with its scope changed, so a
change made in between is rejected. A tag still `Pending` cannot be
published, and kates says so.

### Egress policy

![The egress policy of support/frontend-0, full screen: its metadata and two rules, https and http, with their hostnames](docs/images/egress-policy.png)

`x` on an actor (on the Floor or the actor table) shows its egress policy,
as `kubectl ate get egress-policy <actor> -a <atespace> -o yaml` does,
titled `egress-policy(<atespace>/<name>)`. An actor without one says so:
`Actor support/router-0 has no egress policy. The egress gateway denies all
of its outbound traffic, DNS lookups included.` kates fetches the policy
only when you open it: the actor listing does not say whether one exists, so
there is no column for it.

- `e` opens the policy in your editor, metadata included, and sends what you
  save as `kubectl ate update egress-policy -f` does. Its `metadata.uid` and
  `metadata.version` are the server's preconditions: a policy changed since
  you opened it is refused, and kates says `… changed since it was read; e
  edits the current one`.
- `n`, when there is none, opens a starter manifest (one rule, commented with
  the rule kinds) and creates what you save, as `kubectl ate create
  egress-policy -f` does; its metadata may be left out. Saving it unchanged
  or empty cancels.
- `ctrl+d` opens `<Delete egress policy>`: `Without a policy the egress
  gateway denies all of the actor's outbound traffic, DNS lookups included. A
  running actor loses its access within about 5 seconds.` Type the actor's
  name to confirm. It sends no `--uid` or `--version` guard, as the plugin
  does by default.

Manifests are read as the plugin reads them: one YAML or JSON document,
unknown fields refused, `metadata.atespace` the actor's and `metadata.name`
`default` (filled in when left out).

### Access policy

![The access policy of the support atespace, full screen: an editor and a viewer binding and its metadata](docs/images/access-policy.png)

`x` on an atespace row shows that atespace's access policy, and `:access`
(also `:accesspolicy`) the global one, as `kubectl ate get access-policy -a
<atespace>` and `--global` do. The view is titled `access-policy(support)`
or `access-policy(global)`, and has the same keys as the egress policy view:
`e` replaces the whole policy from your editor (`kubectl ate update
access-policy` takes a manifest file too, with its `uid` and `version` as
preconditions), `n` creates one from a starter manifest that lists the
roles and the `user:` member format, and `ctrl+d` deletes an atespace's
policy after you type the atespace's name. The global policy cannot be
deleted (`kubectl ate delete access-policy` takes only `-a`): `ctrl+d`
there says `the global access policy cannot be deleted; update it with no
bindings instead`. A policy's `metadata.atespace` is always empty, whatever
its scope.

The delete dialog says what it does: every role the policy grants in the
atespace is removed, its members losing them from their next call; roles
granted by the global policy, and the server's bootstrap owners, are not
affected.

### Port forwards

![The Port forward dialog over the actor table: address 127.0.0.1, ports 8000:80 9090, and what it does](docs/images/port-forward.png)

`shift+f` on an actor (k9s's port-forward key) opens `<Port forward>`, with
`kubectl ate proxy actor`'s defaults: address `127.0.0.1` (its `--address`)
and ports `8000:80`. Ports take the plugin's `[local-port:]remote-port`
list: `9090` forwards local 9090 to actor port 9090, `:80` or `0:80` picks a
free local port, and a local port may appear once. `enter` starts every
listener or none.

Each connection to a local port is tunnelled as the plugin tunnels it: a
port-forward of its own to Substrate's `atenet-router` Service, TLS verified
against the cluster's servicedns trust bundle, a client certificate for the
`atenet-client` ServiceAccount obtained with a PodCertificateRequest, and an
HTTP `CONNECT` naming the actor. The router resumes the actor if it is
suspended. Starting the first forward of a session requests that
certificate, which can take a little while, and needs permission to create,
get and delete `podcertificaterequests` in Substrate's namespace; the
notice says `starting port forward to …` until it answers.

![The port forwards table: two forwards with their actor, local address, actor port, connections, bytes and status](docs/images/port-forwards.png)

Forwards run in the background for as long as kates runs. `:portforwards`
(also `:pf`) lists them: actor, local address, actor port, connections open
and in all, bytes in and out, and `Listening` (or why a connection last
failed, or why the listener stopped). `ctrl+d` stops the highlighted one at
once: it is kates's own listener, not a cluster object. Forwarded actors
carry `⇄` in the actor table and their addresses on the Floor's summary
line; the header counts them (`Actors: … · ⇄ 2`) and so does the Pulse.
Quitting closes them all. Under `--readonly`, `shift+f` is refused before
the dialog opens, because a connection resumes a suspended actor. In
`--demo` mode the forwards are simulated: no socket is opened.

### Creating and deleting

`n` creates and `ctrl+d` deletes, on the table of the kind of object, the
way `kubectl ate create` and `delete` do. k9s has no create; `n` ("new") is
kates's own key. Neither does anything on the Pulse or (for `n`) the Floor
but say where to go, and both answer `read-only mode` under `--readonly`.

![The New actor form over the actor table: name summarizer-2, atespace support, template summarizer, the tag being typed with summarizer-v1 offered](docs/images/new-actor.png)

**A new actor, atespace or tag** is a small form: `tab`, `shift+tab`, `↑`
and `↓` move between fields, `→` accepts the completion shown under the
fields, `ctrl+u` clears a field, `enter` sends the form from any field once
nothing is wrong with it, and `esc` cancels. Letters typed into a form never
act as keys.

| Form | Fields | Rules (kubectl ate's) |
|---|---|---|
| `<New actor>` | name, atespace (the scope), template, tag (optional) | template and tag are `<name>` in the actor's atespace or `<atespace>/<name>`, completed from the listed templates and tags; both may be given; a malformed one says `malformed reference "a/b/c" (expected <name> or <atespace>/<name>)`. The actor is created SUSPENDED; `r` resumes it |
| `<New atespace>` | name | a lowercase name: `a-z`, `0-9` and `-` |
| `<New tag>` | name, atespace (the scope), actor, scope | the actor must be SUSPENDED (suspended actors are offered); scope is `atespace` or `published`. The server may upload the actor's snapshot first, so kates waits as for a suspend |

Names follow the server's rule (a lowercase RFC 1123 label) and are checked
as you type. On success the notice says `created support/summarizer-2` and
the new row is selected.

**A new template** opens your editor, as `e` does for an actor, on a starter
manifest: the highlighted template's YAML without its status and the
metadata the server assigns (uid, version, timestamps), or, with no row
highlighted, a skeleton of what the API requires (metadata with the
atespace, a container, CPU and memory limits). Saving sends it as `kubectl
ate create actor-template -f` does, parsed strictly. A manifest left
unchanged or emptied says `create cancelled`; one with no
`metadata.atespace` is refused. Templates are immutable: there is no
update, and creating one whose name is taken fails with the server's
`ActorTemplate <atespace>/<name> already exists`, so give the copy a new
name.

![The Delete actor dialog: Delete actor support/frontend-0? It is RUNNING on pool-a-0, what deleting it does, and the name being typed](docs/images/delete-actor.png)

**Deleting** opens one dialog, `<Delete actor>`, `<Delete template>`,
`<Delete atespace>` or `<Delete tag>`: the object as `atespace/name` (an
atespace by its name), what it is now, what deleting it does, and `Type the
<kind> name to confirm:`. Type the name exactly and press `enter`; a
wrong, partial or differently cased name clears what you typed and sends
nothing; `esc` cancels. There is no bulk delete.

| `ctrl+d` on | Refused by kates when | What the dialog says happens |
|---|---|---|
| an actor (actor table, or the Floor's selected actor) | nothing selected, or the Floor's selection is a count | a running actor's workload is terminated and its worker released; its volumes are detached and deleted; the snapshots it wrote are deleted, tags keep their own copies |
| a template | actors in the view use it: `3 actors use support/web-frontend; delete or repoint them first (enter lists them)` | its golden actor and golden tag go with it; scoped to one atespace, actors of other atespaces are not shown, and the server does not check |
| an atespace | the view shows actors, templates or tags in it: `atespace support holds 8 actors, 4 templates, 2 tags; delete them first` | its access policy and role bindings go with it; the server refuses unless it is empty; deleting the scoped atespace sets the scope to all |
| a tag | — | its snapshot copy is deleted; actors started from it and not suspended since become unrecoverable |

Deleting an actor, a template or a tag runs a workflow on the server inside
one call, so kates waits up to five minutes and the notice shows
`deleting support/frontend-0…` meanwhile. The actor shows `DELETING`; if the
delete is interrupted, `ctrl+d` on the DELETING actor runs it again and the
server carries on. When the server refuses (`Atespace support is not
empty`, `already exists`, a missing permission), the reason stays on the
notice row until the next key.

### Filter

![The Floor filtered to "builder": the panel title reads floor(all)[3] </builder> and the boxes stay in place](docs/images/filter.png)

`/` filters the current screen as you type. On the Floor it matches actor
names and the boxes stay, so you can still see where everything runs; on a
table it matches any cell. The panel title shows the filter as `</text>`.

Keys: `enter` closes the input and keeps the filter, `esc` closes it and
clears the filter.

### Command bar

![The command bar reading ":actors su" with "pport" suggested, dimmed, after the cursor](docs/images/command.png)

`:` opens the command bar above the panel, as in k9s. While you type it
shows the best completion dimmed after the cursor; `tab` or `→` accepts it,
`enter` runs what you typed (an alias or any unique prefix will do). A
resource command takes an atespace the way `:pods <namespace>` does in k9s:
`:actors support` scopes to `support` and lists its actors, and
`:actors all` (or `:actors -`) goes back to every atespace. See the
[command bar reference](#key-reference).

### Help

![The help dialog listing every key, with the kates and Substrate versions](docs/images/help.png)

`?` opens the help dialog: the kates version, the Substrate version it was
built for, and every key.

Keys: `?` or `esc` to close, `q` to quit.

### Read-only mode

![kates started with --readonly: the header shows [RO], the action hints are dimmed and pressing ctrl+s says read-only mode](docs/images/readonly.png)

With `--readonly` the header's context reads `[RO]` instead of `[RW]`, the
suspend, resume, revert, edit, mark, scale, resources, new, publish and
delete hints are dimmed, and those keys answer `read-only mode`. Everything else works.

### Compact layout

![The Pulse in an 80×24 terminal: two panels to a row, without their bottom borders, and the newest change](docs/images/pulse-compact.png)

On a terminal too short for every panel, the Pulse shortens its lists first,
then drops the panels' bottom borders, so an 80×24 terminal still shows
every panel and the newest change.

![kates in an 80×23 terminal: a one-line header, the panel, and the key hints on one line under it](docs/images/floor-compact.png)

Below 80 columns or 24 rows the header collapses to one line:
`kates ▸ <context> ▸ <scope> ▸ as <identity>`, then the filter, marks and
`🔒 readonly` when they apply, and the status and counts on the right. The
key hints move to one line under the panel, dropping from the right but
always keeping `<?> Help`. Below 60×12, kates shows
`terminal too small (need 60x12)` and ignores every key except `q` and
`ctrl+c` to quit and `esc` to cancel an open dialog or input; a dialog open
when the terminal shrank stays open but cannot be confirmed until the
terminal is large enough again.

### Doctor

![The output of kates doctor --demo: eight passing checks and two notes](docs/images/doctor.png)

`kates doctor` checks the connection, the identity and each read, then exits.
See [kates doctor](#kates-doctor).

## Installation

Requirements:

- macOS or Linux, on Intel or ARM. Windows is not supported in this release.
- Go 1.27 or later (the version in `go.mod`), only if you build from source.
- A terminal with UTF-8 and at least 60 columns by 12 rows (80×24 or more
  for the full header).
- For a real cluster: a kubeconfig with access to a cluster running Agent
  Substrate v1.0.1. The demo needs nothing.

Download a release: pick the archive for your system from the
[releases page](https://github.com/kevin-shelaga/kates/releases), check it
against `checksums.txt`, unpack it and put `kates` on your `PATH`:

```sh
tar -xzf kates_*_darwin_arm64.tar.gz
mv kates ~/.local/bin/
```

Or install with Go:

```sh
go install github.com/kevin-shelaga/kates/cmd/kates@latest
```

Or build from a clone, into `bin/kates`:

```sh
make build
```

Build and copy the binary to `~/.local/bin/kates` (make sure that directory
is on your `PATH`):

```sh
make install
```

The name is how "k8s" is said aloud. If you would like to type it that way,
add an alias to your shell profile (kates does not install one, because `k8s`
is already a command or alias on many machines):

```sh
alias k8s=kates
```

Check what you have:

```sh
kates version
```

It prints `kates <version> (substrate v1.0.1)`. `make build` sets the kates
version from `git describe --tags --always --dirty`; a plain `go build`
reports `dev`. The Substrate version is the API release kates was compiled
against.

## Connecting to a cluster

kates connects the way `kubectl ate` does, and reads the same kubeconfig.

```sh
kates                                   # current kubeconfig context
kates --context staging                 # another context
kates --kubeconfig ~/.kube/other.yaml   # another kubeconfig file
```

In cluster mode kates first prints `connecting to <context>…` (on stderr),
so a slow API server does not look like a hang; it prints nothing more once
the UI starts.

**Keep a debug log the first time.** kates hides what the Kubernetes and gRPC
client libraries write, so it cannot draw over the UI. On a first connection
to a cluster, pass `--debug-log <file>` to keep it:

```sh
kates --debug-log /tmp/kates.log
```

The file is created with mode 0600 and kates writes no token to it. If the
process crashes, the panic and its trace are printed to the terminal as well.
If the UI recovers from a panic, its trace is printed to the terminal after
the terminal is restored, or, with `--debug-log`, is in that file.

**Log in to the cluster first.** kates never prompts for cluster login while
the UI is open. If your kubeconfig uses a credential plugin (common on managed
clusters), the plugin may run again during the session to renew the cluster
credential, but it cannot read the terminal, and anything it writes to stderr
goes to the `--debug-log` file or is discarded. A plugin that needs to ask you
something fails instead, with `kates is using the terminal; authenticate
first, for example by running kubectl once`. Run any `kubectl` command once
before starting kates so the plugin has a valid cached login.

**Reaching ate-api.** By default kates opens a Kubernetes port-forward to the
first ready pod behind the ate-api Service (`api` in namespace `ate-system`,
port 443) and talks gRPC over it. If the tunnel drops, kates re-establishes
it in the background and the connection resumes; the header's status shows
`stale` or `disconnected` meanwhile. If ate-api is reachable directly, skip
the port-forward:

```sh
kates --endpoint ate-api.example.internal:443
```

**TLS trust.** kates verifies ate-api's serving certificate against the
cluster's own trust bundles: the live `ClusterTrustBundle` objects (label
`podcert.ate.dev/canarying=live`) for the signer
`servicedns.podcert.ate.dev/identity`, using the `certificates.k8s.io/v1` API
or, on older clusters, `v1beta1`. The certificate must be valid for the
Service's DNS name (`api.ate-system.svc` by default), whether you use the
port-forward or `--endpoint`. TLS 1.3 is required. There is no option to skip
verification, and the bearer token is only ever sent over the verified
channel.

**Environment overrides.** For an install that is not in the default layout:

| Variable | Default | Meaning |
|---|---|---|
| `ATE_NAMESPACE` | `ate-system` | Namespace ate-api runs in |
| `ATE_API_SERVICE_NAME` | `api` | Service that fronts ate-api |
| `ATE_CLIENT_SERVICE_ACCOUNT` | `ate-client` | ServiceAccount the default token is minted for |

The Service DNS name, which is both the TLS server name and the default
token's audience, is `<ATE_API_SERVICE_NAME>.<ATE_NAMESPACE>.svc`.

`NO_COLOR` set to any non-empty value turns colour off; state is always also
shown by glyph and word, and the selection stays visible in reverse video.

## Identity and permissions

**The default identity is shared.** Without `--token-file`, kates asks
Kubernetes for a one-hour token for the ServiceAccount
`system:serviceaccount:ate-system:ate-client`, exactly as `kubectl ate` does,
and renews it before it expires. Everyone who connects this way is the same
principal to ate-api, so what you do cannot be told apart from what anyone
else does, and you get whatever that ServiceAccount is allowed. Minting the
token needs Kubernetes permission to create `serviceaccounts/token` for it.

**Use your own identity with `--token-file`.**

```sh
kates --token-file ~/.config/ate/token
```

The file is read once when kates starts, so a mistyped path or an empty file
fails at once with an error naming the path (never its contents), before any
port-forward or connection is opened. After that it is read again for every
call, so a process that rewrites it keeps kates's token fresh. To pass a token on standard input instead:

```sh
kates --token-file - < ~/.config/ate/token
```

A token read from standard input is read once and cannot be refreshed: when
it expires, the status shows `token expired or rejected` and you need to
restart kates with a new one.

**The identity is always in the header**, on the `Identity:` line (after `as`
in the one-line header): the ServiceAccount followed by `(shared)`,
`token-file <path>`, or `stdin token`. The token itself is never shown or
logged.

**What each permission unlocks.** ate-api checks these on every call; roles
inherit (an owner is an editor, an editor is a viewer, a global role applies
to every atespace):

| kates needs | Permission | Usually granted to |
|---|---|---|
| Atespace table, names and header shortcuts | `can_list_atespaces`, global | Global viewer |
| Actors in all atespaces (the default scope) | `can_list_actors`, global | Global viewer |
| Actors in one atespace (`-a`, `:atespace`, digits) | `can_list_actors` on that atespace | Atespace viewer |
| Worker boxes and the worker table | `can_list_workers`, global | Global viewer |
| Template table | `can_list_actor_templates` in the scope | Atespace viewer |
| Tag table | `can_list_tags` in the scope | Atespace viewer |
| YAML view | `can_get` on the object | Atespace viewer |
| Suspend / revert | `can_suspend` / `can_revert` on the actor | Editor of its atespace |
| Resume | `can_resume` on the actor | Editor of its atespace |
| Edit | `can_update` on the actor | Editor of its atespace |
| New actor | `can_create_actor` on its atespace, `can_use_template` on the template, `can_use_tag` on the tag when one is given | Editor of its atespace; viewer of the template's atespace; editor of the tag's atespace |
| Delete an actor | `can_delete` on the actor | Editor of its atespace |
| New template | `can_create_actor_template` on its atespace | Atespace editor |
| Delete a template | `can_delete` on the template | Editor of its atespace |
| New atespace | `can_create_atespace`, global | Global owner |
| Delete an atespace | `can_delete` on the atespace | Atespace owner |
| New tag | `can_create_tag` on the actor's atespace | Atespace editor |
| Publish or unpublish a tag | `can_get` and `can_update` on the tag | Editor of its atespace |
| Delete a tag | `can_delete` on the tag | Editor of its atespace |
| Egress policy view (`x` on an actor) | `can_get_egress_policy` on the actor | Viewer of its atespace |
| New, edit, delete an egress policy | `can_create_egress_policy` / `can_update_egress_policy` / `can_delete_egress_policy` on the actor | Editor of its atespace |
| Access policy view (`x` on an atespace, `:access`) | `can_get_access_policy` on the atespace, or global | Atespace viewer; global viewer |
| New, edit, delete an access policy | `can_create_access_policy` / `can_update_access_policy` / `can_delete_access_policy` | Atespace owner; global owner for the global one |

These are the names in Substrate's authorization guide
(`docs/guides/authorization.md` in the Substrate module).

From Kubernetes, kates also needs: to read `ClusterTrustBundle` objects; for
the port-forward, to get the ate-api Service, list its pods and create
`pods/portforward` in `ate-system`; for logs, to get `pods/log` in the worker
pods' namespace; for live usage, to list `pods` in the `metrics.k8s.io`
API in that namespace; for the pool table, to list `workerpools` in the
`ate.dev` API (cluster-wide, or in `ate-system` and the worker namespaces);
to scale a pool up, to `get` and `update` (or `patch`) `workerpools/scale`
in the pool's namespace; to scale a pool down or delete a worker, the same
plus `get` and `patch` on `pods` in the pool's namespace; and to resize a
pool's workers, `get` and `patch` on `workerpools.ate.dev` in the pool's
namespace; for a port forward (`shift+f`), to `create`, `get` and `delete`
`podcertificaterequests` in `ate-system` (the router client certificate,
for the `atenet-client` ServiceAccount, whose SPIFFE ID the install must
allow as an ingress client), and to get the `atenet-router` Service, list
its pods and create `pods/portforward` in `ate-system`. These Kubernetes calls use your kubeconfig
identity, not the Substrate token.

If you can only see one atespace, start kates scoped to it:

```sh
kates -a support --token-file ~/.config/ate/token
```

**When something is denied**, kates keeps going and says what is missing:

- A screen whose list call failed shows why instead of an empty list, for
  example `workers unavailable: permission denied (can_list_workers)`. When
  actors are denied in the all atespaces scope, the hint comes first:
  `actors unavailable — try -a <atespace> or :atespace <name> · permission
  denied (can_list_actors)`. When earlier actors are still on the Floor, a
  line under the shelf says `actors unavailable: <reason>; showing the last
  list`.
- When every ate-api list is denied, the status says `access denied` (not
  `disconnected`: the server answered).
- If workers cannot be listed, the Floor says `workers hidden: …` and still
  draws a box for every worker that a listed actor is placed on.
- A denied action shows `denied: missing can_suspend` (or the permission in
  question) and leaves the actor as it was.
- Live usage that cannot be read shows `—` in the worker table.
- Pools that cannot be listed say why in the pool table, for example
  `pools unavailable: listing workerpools.ate.dev is forbidden`; `ctrl+d` on
  a worker then says `cannot delete <worker>: pools unavailable: …`.
- If atespaces cannot be listed, the header shows no atespace shortcuts and
  `1`–`9` do nothing; `:atespace <name>` and `-a` still work.

## Command reference

```text
kates [flags]          open the UI
kates doctor [flags]   check connection, identity and read access, then exit
kates version          print the kates version and the Substrate version it is built for
kates completion       print a shell completion script (bash, zsh, fish, powershell)
kates help             help for any command
```

The flags you will use most: `--demo`, `--context`, `-a`/`--atespace`,
`--token-file` and `--readonly`.

<details>
<summary><strong>All flags</strong></summary>

| Flag | Default | Commands | Meaning |
|---|---|---|---|
| `--context` | current context | `kates`, `doctor` | kubeconfig context to use |
| `--kubeconfig` | kubectl's loading rules (`KUBECONFIG`, then `~/.kube/config`) | `kates`, `doctor` | kubeconfig file |
| `--endpoint` | port-forward to the ate-api Service | `kates`, `doctor` | ate-api gRPC address, `host:port` |
| `--token-file` | mint a token for the shared ServiceAccount | `kates`, `doctor` | bearer token file, or `-` to read one from stdin |
| `--demo` | off | `kates`, `doctor` | use the built-in simulated cluster |
| `--debug-log` | off | `kates`, `doctor` | append Kubernetes and gRPC client logs to this file (created with mode 0600), and, while the UI runs, anything else written to stderr; not shown in `--help` |
| `-a`, `--atespace` | all atespaces | `kates`, `doctor` | atespace to show at start; for `doctor`, the atespace to list actors in |
| `--refresh` | `2s` | `kates` | refresh interval; at least `500ms` |
| `--preview` | off | `kates`, `doctor` | allow the use of preview features enabled on the server: every call carries `Ate-Preview-Allowed: true`, as `kubectl ate --preview` sends; shown as `[preview]` in the header, `preview on` on the Pulse, and a `preview` line in `kates doctor` |
| `--readonly` | off | `kates` | disable every change: suspend, resume, revert, edit, scaling or resizing a pool, deleting a worker, creating or deleting actors, templates, atespaces and tags, publishing a tag, creating, updating or deleting egress and access policies, and port forwarding |

</details>

Exit status: `0` on a normal quit; `1` when the connection cannot be opened
(kates prints the reason and `run "kates doctor" for details`), when a flag is
invalid, or when `kates doctor` finds that neither atespaces nor actors can
be listed (with `-a`, that actors cannot be listed in that atespace).

## kates and kubectl ate

kates offers what the `kubectl ate` plugin offers, presented as k9s
presents things. Every plugin command and where it is in kates:

| `kubectl ate` | kates |
|---|---|
| `get actor(s)` | `a`, `:actors [atespace]`; the Floor (`:floor`) |
| `get worker(s)`, `top workers` | `w`; usage in the `USAGE` column, the Pulse |
| `get actor-template(s)` | `t`, `:templates [atespace]` |
| `get atespace(s)` | `s`, `:atespaces` |
| `get tag(s)` | `g`, `:tags [atespace]` |
| `get … -o yaml` | `y` on any row |
| `create actor` | `n` on the actor table |
| `update actor` | `e` on an actor (its YAML in your editor) |
| `delete actor` | `ctrl+d` on an actor |
| `resume actor` / `suspend actor` / `revert actor` | `r` / `ctrl+s` / `v` |
| `suspend actor --mode async\|sync` | `m` in the suspend dialog (async by default) |
| `logs actor` | `l` |
| `logs actor --source` / `-c` | `shift+s` / `shift+n` in the logs view |
| `create actor-template -f` | `n` on the template table (your editor) |
| `delete actor-template` | `ctrl+d` on a template |
| `create atespace` / `delete atespace` | `n` / `ctrl+d` on the atespace table |
| `create tag` / `delete tag` | `n` / `ctrl+d` on the tag table |
| `update tag --scope` | `e` on a tag |
| `get egress-policy` | `x` on an actor |
| `create`/`update`/`delete egress-policy` | `n` / `e` / `ctrl+d` in the egress policy view |
| `get access-policy -a` / `--global` | `x` on an atespace / `:access` |
| `create`/`update access-policy` | `n` / `e` in the access policy view |
| `delete access-policy -a` | `ctrl+d` in an atespace's access policy view (the global one cannot be deleted) |
| `proxy actor` | `shift+f` on an actor; `:pf` lists and stops forwards |
| `--preview` | `--preview` |
| `admin …` (CA and JWT key pools) | intentionally not covered |

Pools (`o`, scaling, resizing, deleting a worker) use the WorkerPool
resource in Kubernetes, as `kubectl scale workerpool` and `kubectl edit
workerpool` would.

## The screen

From top to bottom:

- **Header** (seven rows). The facts column: `Context:` (with `[RW]`, or
  `[RO]` in read-only mode, then `[preview]` under `--preview`), `Identity:`, `Atespace:` (the scope, `all` by
  default), `Kates:` and `Substrate:` versions, `Actors:` (counts of running,
  suspended and crashed actors, plus `N marked` when marks are set and
  `⇄ N` while N port forwards listen) and
  `Status:` (`⟳ 2s`, the refresh interval, replaced when something is wrong
  by `token expired or rejected`, `version mismatch (built for v1.0.1)`,
  `disconnected`, `access denied` or `stale 40s`; `stale` also appears when
  no refresh has arrived for three refresh intervals).
  Next, the atespace shortcuts: `<0> all` and the first nine atespaces in
  name order with digits `1`–`9`, the current scope underlined. Then the key
  hints as `<key> Label` columns; hints whose key does nothing for the
  current selection are dimmed. The logo sits on the right when the terminal
  is at least 100 columns wide. When the header is too narrow, hint columns
  are dropped from the right, but `<?> Help` always stays.
- **Prompt row.** While the command bar (`:`) or the filter (`/`) is open, its
  input line appears above the panel.
- **Panel.** One bordered panel, titled `view(scope)[count]`, for example
  `pulse(all)` (the Pulse has no count), `floor(all)[14]`, `actors(support)[8]`, `workers[3]`, `templates[8]`,
  `atespaces[2]` or `pools[1]`; ` </text>` is appended while a filter is set. A YAML or
  logs view is titled `yaml(<atespace>/<name>)` or `logs(<atespace>/<name>)`.
- **Crumbs.** The navigation stack as chips, such as `<pulse> <workers>
  <actors pool-a-0>`, ending in `<yaml>` or `<logs>` while a view is open;
  `esc` walks back along it.
- **Notice row.** The outcome of the last action, or why a key did nothing.
  An action shows `suspending <atespace>/<name>…` (or `resuming`,
  `reverting`) as soon as it is sent, replaced by the result when the server
  answers. Errors are red and stay until the next key press; other notices
  clear after a few seconds or at the next key.
- **Dialogs.** Confirmations, the scale, resources and delete-worker dialogs and help are drawn as
  dialogs centred over the screen.

## Key reference

`?` shows every key inside the UI, with the version. The keys you will use
most:

| Key | Action |
|---|---|
| `←` `↓` `↑` `→` / `h` `j` `k` | move the selection; on the Pulse, between panels and rows |
| `tab` / `shift+tab` | the next / previous Pulse panel |
| `enter` | open what is selected; on the Pulse, drill down |
| `p` | the Pulse |
| `ctrl+s` / `r` / `v` | suspend (confirm `y`, `m` for async or sync) / resume / revert (type the name) |
| `x` | an actor's egress policy, or an atespace's access policy, full screen |
| `shift+f` | port-forward local ports to the selected actor |
| `space` | mark the selected actor for a bulk suspend |
| `y` / `l` / `e` | YAML / logs / edit of the selected actor (`y` works on every table) |
| `a` / `w` / `t` / `s` / `o` / `g` | open the actors / workers / templates / atespaces / pools / tags table |
| `n` | actors, templates, atespaces or tags table: create one (a form; a template in your editor) |
| `+` / `-` / `=` | pool table: scale the selected pool (one more / one fewer / the current count in the dialog) |
| `e` on a pool | change the CPU and memory of the pool's workers |
| `ctrl+d` | delete the selected actor, template, atespace, tag or empty worker (type its name); stop a port forward |
| `e` on a tag | publish or unpublish it (`y` to confirm) |
| `/` / `:` | filter / command bar |
| `0`–`9` | scope: all atespaces, or the numbered one in the header (in the logs view: tail, head, time ranges) |
| `esc` | close a YAML or logs view, clear marks on the Floor, or go back |
| `?` / `q` | help / quit |

The actor keys act on one actor, so they do nothing on the Pulse but say
`pick an actor first: press a`.

<details>
<summary><strong>Global keys</strong></summary>

| Key | Action |
|---|---|
| `q` | quit |
| `ctrl+c` | quit, from anywhere, including dialogs and inputs |
| `?` | toggle the help dialog |
| `a` / `w` / `t` / `s` / `o` / `g` | open the actors / workers / templates / atespaces / pools / tags table (same as `:actors`, `:workers`, `:templates`, `:atespaces`, `:pools`, `:tags`) |
| `p` | the Pulse (same as `:pulse`) |
| `:` | open the command bar |
| `/` | filter the current screen |
| `0` | show all atespaces |
| `1`–`9` | show the atespace with that number in the header |
| `↑` `↓` / `k` `j` | move the selection |
| `enter` | open what is selected (see each screen) |
| `y` | show what is selected as YAML, full screen |
| `esc` | in a YAML or logs view, go back; on the Floor, clear marks; on the Pulse, clear the filter; on a table, go back |

</details>

<details>
<summary><strong>Pulse</strong></summary>

| Key | Action |
|---|---|
| `tab` / `shift+tab` | next / previous panel |
| `←` / `h`, `→` | the panel to the left / right |
| `↑` / `k`, `↓` / `j` | the previous / next row in the actors, list and changes panels; past the first or last row, the panel above / below |
| `enter` | actors row: actor table of that state; atespace row: scope to it and list its actors; template or worker row: its actors; change: the actor table with that actor selected; workers or capacity: the worker table |
| `/` | filter the atespace, template and worker lists and the changes feed |
| `ctrl+s` `r` `v` `space` `e` `l` `y` `x` `shift+f` | nothing: `pick an actor first: press a` |
| `ctrl+d` | nothing: `open a table and select a row first: a w t s g` |
| `n` | nothing: `press n on the actors, templates, atespaces or tags table` |
| `+` `-` `=` | nothing: `press o and select a pool to scale it` |
| `esc` | clear the filter |

</details>

<details>
<summary><strong>Floor</strong></summary>

| Key | Action |
|---|---|
| `←` / `h`, `→` | previous / next actor on the screen, wrapping around; a count (collapsed shelf row or box in count mode) is one stop, on which the action keys are disabled |
| `↑` / `k`, `↓` / `j` | nearest actor in the row above / below |
| `enter` | actor table with this actor selected; on a collapsed shelf row, the actors on that shelf row; on a box in count mode, the actors on that worker |
| `y` | the selected actor's YAML |
| `l` | the selected actor's logs (running actors only) |
| `e` | edit the selected actor in your editor |
| `ctrl+s` | suspend the selected actor, or the visible marked actors (confirm with `y`) |
| `r` | resume the selected actor |
| `v` | revert the selected actor (type its name to confirm) |
| `space` | mark or unmark the selected actor |
| `ctrl+d` | delete the selected actor (`<Delete actor>`, type its name); refused on a count |
| `x` | the selected actor's egress policy |
| `shift+f` | port-forward to the selected actor (`<Port forward>`) |
| `+` `-` `=` | nothing: `press o and select a pool to scale it` |
| `esc` | clear all marks |

</details>

<details>
<summary><strong>Actor table</strong></summary>

| Key | Action |
|---|---|
| `↑` / `k`, `↓` / `j` | move the selection |
| `y`, `l`, `e` | YAML, logs, edit of the highlighted actor |
| `ctrl+s`, `r`, `v`, `space` | as on the Floor |
| `n` | a new actor (`<New actor>`) |
| `ctrl+d` | delete the highlighted actor (`<Delete actor>`); also on a DELETING actor, to run its delete again |
| `x`, `shift+f` | as on the Floor; `⇄` follows a forwarded actor's name |
| `esc` | back to the previous table, or to the Pulse or the Floor it was opened from |

</details>

<details>
<summary><strong>Template, worker and atespace tables</strong></summary>

| Key | Action |
|---|---|
| `↑` / `k`, `↓` / `j` | move the selection |
| `enter` | templates: actor table for that template; workers: actor table for that worker; atespaces: scope to it and return to the Pulse (or the Floor) |
| `y` | the highlighted row's YAML |
| `+` `-` `=` | workers: `press o for pools to scale one`; elsewhere `press o and select a pool to scale it` |
| `ctrl+d` | workers: delete that worker, if it holds no actor (the `<Delete worker>` dialog); templates and atespaces: delete it (`<Delete template>`, `<Delete atespace>`) |
| `n` | templates: a new template in your editor; atespaces: a new atespace (`<New atespace>`) |
| `x` | atespaces: the atespace's access policy |
| `e` | answers why it cannot edit: templates have no update call in Substrate v1; workers and atespaces are not actors |
| `esc` | back |

</details>

<details>
<summary><strong>Tag table</strong></summary>

| Key | Action |
|---|---|
| `↑` / `k`, `↓` / `j` | move the selection |
| `y` | the tag's YAML |
| `n` | a new tag (`<New tag>`) |
| `e` | publish or unpublish it (`<Publish tag>` / `<Unpublish tag>`, `y` to confirm) |
| `ctrl+d` | delete it (`<Delete tag>`) |
| `esc` | back |

</details>

<details>
<summary><strong>Port forwards table (<code>:pf</code>)</strong></summary>

| Key | Action |
|---|---|
| `↑` / `k`, `↓` / `j` | move the selection |
| `ctrl+d` | stop the highlighted forward, at once |
| `esc` | back |

</details>

<details>
<summary><strong>Policy views (<code>x</code>, <code>:access</code>)</strong></summary>

| Key | Action |
|---|---|
| `↑` / `k`, `↓` / `j`, `pgup` / `pgdn` | scroll |
| `e` | edit the policy in your editor and update it |
| `n` | when there is none, create one from a starter manifest in your editor |
| `ctrl+d` | delete it (`<Delete egress policy>`, `<Delete access policy>`; type the actor's or atespace's name); never the global access policy |
| `esc` | back to the screen and selection you came from |

</details>

<details>
<summary><strong>Forms (<code>n</code>)</strong></summary>

| Key | Action |
|---|---|
| `tab` / `↓`, `shift+tab` / `↑` | next / previous field |
| `→` | accept the completion shown under the fields |
| `backspace`, `ctrl+u` | delete a character, clear the field |
| `enter` | create, from any field, once nothing is wrong; otherwise say what is |
| `esc` | cancel; nothing is sent |

</details>

<details>
<summary><strong>Pool table</strong></summary>

| Key | Action |
|---|---|
| `↑` / `k`, `↓` / `j` | move the selection |
| `enter` | worker table limited to that pool |
| `y` | the WorkerPool's YAML |
| `+` / `-` / `=` | scale the pool: the `<Scale pool>` dialog with one more, one fewer or the current count |
| `e` | change the CPU and memory of its workers (the `<Resources>` dialog) |
| `esc` | back |

</details>

<details>
<summary><strong>YAML view</strong></summary>

| Key | Action |
|---|---|
| `↑` / `k`, `↓` / `j` | scroll a line |
| `pgup` / `pgdn` | scroll a page |
| `e` | edit the actor (actors only) |
| `esc` | back to the screen and selection you came from |

</details>

<details>
<summary><strong>Logs view</strong></summary>

| Key | Action |
|---|---|
| `s` | autoscroll on (jump to the newest line) or off (hold the view) |
| `w` | wrap long lines, or cut them with `…` |
| `t` | show or hide the time column |
| `f` | full screen: the whole terminal, or back in the frame |
| `↑` / `k`, `↓` / `j` | scroll a row; up turns autoscroll off, reaching the newest row turns it on |
| `pgup` / `ctrl+b`, `pgdn` / `ctrl+f` | scroll a page |
| `g` / `home` / `1` | the oldest line (head) |
| `G` / `end` | the newest line, autoscroll on |
| `0` | the newest line, autoscroll on, and the usual tail again after a time range |
| `2` / `3` / `4` / `5` / `6` | restart the stream from the last 1m / 5m / 15m / 30m / 1h |
| `←` / `h`, `→` / `l` | unwrapped: scroll the text sideways |
| `m` | mark the end of the log with a rule and the time |
| `c` | copy the lines to the clipboard (OSC 52) |
| `shift+c` | clear the view; the stream goes on |
| `ctrl+s` | save the lines to a file under `$TMPDIR/kates-logs`; the notice shows the path |
| `shift+s` | the next source: all, containers, lifecycle; restarts the stream |
| `shift+n` | the next container: all, each of the template's, `_sandbox`; refused under lifecycle |
| `esc` | back to the screen and selection you came from; `l` there restarts the stream |

</details>

<details>
<summary><strong>Command bar (<code>:</code>)</strong></summary>

Commands and aliases are matched without regard to case; a prefix of a
command or alias also works and runs the command the dimmed suggestion
offers for it (`:wo` is workers, `:workerp` is pools, `:tem` templates).

| Command | Aliases | Action |
|---|---|---|
| `pulse` | `pulses`, `pu`, `home` | the Pulse |
| `actors [atespace]` | `actor`, `a`, `ac` | the actor table; with an atespace, scoped to it first |
| `workers` | `worker`, `w`, `wk`, `ws` | the worker table |
| `pools` | `pool`, `workerpools`, `workerpool`, `wp`, `po` | the pool table |
| `templates [atespace]` | `template`, `t`, `tpl` | the template table; with an atespace, scoped to it first |
| `tags [atespace]` | `tag`, `tg`, `g` | the tag table; with an atespace, scoped to it first |
| `atespaces` | `atespace`, `as`, `s`, `ns` | the atespace table |
| `atespace <name>` | | scope to one atespace |
| `floor` | | the Floor |
| `access` | `accesspolicy`, `access-policy`, `accesspolicies` | the global access policy, full screen |
| `portforwards` | `pf`, `portforward`, `port-forwards`, `port-forward` | the port forwards table |
| `q` | `quit`, `q!` | quit |

The atespace argument works like k9s's `:pods <namespace>`:
`:actors support` scopes to `support` and lists its actors, `:actors all`
or `:actors -` scopes to every atespace. It is completed from the atespaces
kates can list. `:workers`, `:pools`, `:atespaces`, `:pulse` and `:floor`
take no argument and say so. An unknown command says
`unknown command: <text>`, naming the closest command when there is one:
`unknown command: wokrers (did you mean workers?)`.

| Key | Action |
|---|---|
| `tab` or `→` | accept the dimmed suggestion |
| `enter` | run what is typed |
| `↑` / `↓` | earlier / later commands of this session |
| `backspace` | delete a character; on an empty prompt, close it |
| `ctrl+u` / `ctrl+w` | clear the line / the last word |
| `esc` | close without running |

</details>

<details>
<summary><strong>Filter (<code>/</code>)</strong></summary>

The filter applies as you type. On the Floor it matches actor names; on the
Pulse, the atespace, template and worker names and the changes feed; on a
table it matches any cell. Matching ignores case. Opening another screen
clears it.

| Key | Action |
|---|---|
| `enter` | close the input and keep the filter (shown in the panel title as `</text>`) |
| `esc` | close the input and clear the filter |
| `backspace` | delete a character |

</details>

<details>
<summary><strong>Confirmation dialogs</strong></summary>

| Dialog | Text | Confirm | Cancel |
|---|---|---|---|
| `<Suspend>` | `Suspend <atespace>/<name>? [y/N]`, `Suspend N actors? [y/N]`, then the two modes, the chosen one marked | `y` (`m` or `tab` switches async / sync first) | `n`, `enter` or `esc`; other keys are ignored |
| `<Revert>` | `Revert <atespace>/<name> to its latest snapshot? This discards current state. Type the actor name to confirm:` | type the name exactly, then `enter` | `esc`; `enter` with a wrong name clears what you typed |
| `<Scale pool>` | `Pool: <namespace>/<pool>`, `Replicas: [4]   3 → 4`, what it means, the pods a decrease removes; digits or `↑` `↓` set 0–1000 | `enter` for an increase of 10 or fewer; otherwise `enter`, then type the pool's name and `enter` | `esc` |
| `<Resources>` | `Pool: <namespace>/<pool>`, the four values, each change as `old → new`, the rollout and the actors it affects | `enter`, then type the pool's name and `enter` | `esc` |
| `<Delete worker>` | `Delete worker pod <pod> of pool <namespace>/<pool>?`, `Workers: 4 → 3`, what happens, `Type the pod name to confirm:` | type the pod name exactly, then `enter` | `esc`; `enter` with a wrong name clears what you typed |
| `<Delete actor>`, `<Delete template>`, `<Delete atespace>`, `<Delete tag>` | `Delete <kind> <atespace>/<name>?`, what it is now, what deleting it does, `Type the <kind> name to confirm:` | type the name exactly, then `enter` | `esc`; `enter` with a wrong name clears what you typed |
| `<Publish tag>`, `<Unpublish tag>` | `Publish <atespace>/<name>?`, who may then use it, `[y/N]` | `y` | `n`, `enter` or `esc` |
| `<New actor>`, `<New atespace>`, `<New tag>` | the fields, what is wrong, what it does | `enter` once nothing is wrong | `esc` |
| `<Delete egress policy>`, `<Delete access policy>` | `Delete the egress policy of actor <atespace>/<name>?` (or of atespace `<name>`), what deleting it does, `Type the actor (atespace) name to confirm:` | type the name exactly, then `enter` | `esc` |
| `<Port forward>` | address, ports, what it does and needs | `enter` once nothing is wrong | `esc` |

While a dialog is open it takes every key except `ctrl+c`. If its actor
disappears from the cluster, the dialog closes and says
`<atespace>/<name> is gone` (for the delete-worker dialog, `<worker> is
gone`; for the scale and resources dialogs, `<namespace>/<pool> is
gone`). Revert still asks for the bare actor name.

</details>

<details>
<summary><strong>Help dialog</strong></summary>

| Key | Action |
|---|---|
| `?` or `esc` | close |
| `q` | quit |

</details>

## Actor and worker states

### Actors

| Glyph | State | Colour | Meaning |
|---|---|---|---|
| `●` | RUNNING | green | Running on a worker |
| `◐` | RESUMING | cyan | Being restored from its latest snapshot onto a worker |
| `◐` | SUSPENDING | yellow | Being checkpointed to a new snapshot |
| `○` | SUSPENDED | dim grey | Saved to a snapshot, using no worker; on the `parked` shelf |
| `↺` | REVERTING | magenta | Being returned to its durable snapshot; ends SUSPENDED |
| `✖` | CRASHED | bold red | Stopped by a failure; the summary line shows the crash reason |
| `◐` | DELETING | red | Being deleted |
| `?` | UNSPECIFIED | dim grey | No state reported |

### Workers

The state is shown in each box title and in the worker table.

| State | Meaning |
|---|---|
| ACTIVE | Ready; new actors can be placed on it |
| DRAINING | The pod is terminating; nothing new is placed on it, and it never becomes active again |
| UNAVAILABLE | Registered but not ready, or restarting; nothing new is placed on it. Every worker starts here |
| UNSPECIFIED | No state reported |

## Actions and safety

| Action | Key | Allowed when the actor is | Confirmation | What happens |
|---|---|---|---|---|
| Suspend | `ctrl+s` | RUNNING | `y` in the `<Suspend>` dialog | Checkpointed to a new snapshot and released from its worker; moves to the `parked` shelf |
| Resume | `r` | SUSPENDED, or RESUMING to retry | none | Restored from its latest snapshot onto a worker |
| Revert | `v` | RUNNING, CRASHED or SUSPENDED | type the actor's name in the `<Revert>` dialog | Returned to SUSPENDED at its durable snapshot; anything since is discarded |
| Edit | `e` | any state | save a changed file in your editor | The actor is updated; changes take effect on its next resume (see [Editing an actor](#editing-an-actor)) |
| Scale a pool up | `+` or `=` | (on a pool) | `enter` in the `<Scale pool>` dialog; above 10 more, the pool's name typed too | The WorkerPool's desired replicas rise to the count; the new worker pods register as workers |
| Scale a pool down | `-` or `=` | (on a pool with at least as many empty registered workers as it loses) | the pool's name typed in the `<Scale pool>` dialog | The empty workers the dialog names are marked to go first and the desired replicas drop to the count |
| Resize a pool's workers | `e` | (on a pool) | the pool's name typed in the `<Resources>` dialog | The WorkerPool's CPU and memory requests and limits change; every worker is replaced, about 10% at a time |
| Delete a worker | `ctrl+d` | (on a worker in the worker table that holds no actor) | type the worker's pod name in the `<Delete worker>` dialog | That worker's pod is removed and its WorkerPool's desired replicas drop by one |
| New actor | `n` | (on the actor table) | `enter` in the `<New actor>` form | A SUSPENDED actor is recorded, from the template's golden snapshot or the tag's |
| Delete an actor | `ctrl+d` | any state; DELETING runs the delete again | type the actor's name in `<Delete actor>` | Its workload is terminated, its worker released, its volumes and the snapshots it wrote deleted; tags keep their copies |
| New template | `n` | (on the template table) | save a manifest that differs from the starter | The template is recorded; the server builds its golden snapshot afterwards |
| Delete a template | `ctrl+d` | no actor in the view uses it | type its name in `<Delete template>` | It is deleted with its golden actor and golden tag |
| New atespace | `n` | (on the atespace table) | `enter` in `<New atespace>` | The atespace is recorded |
| Delete an atespace | `ctrl+d` | the view shows nothing in it | type its name in `<Delete atespace>` | It is deleted with its access policy, if the server finds it empty |
| New tag | `n` | (on the tag table) | `enter` in `<New tag>` | The suspended actor's snapshot is copied under the tag |
| Publish or unpublish a tag | `e` | (on a Ready tag) | `y` in `<Publish tag>` / `<Unpublish tag>` | Its scope flips between atespace and published |
| Delete a tag | `ctrl+d` | (on a tag) | type its name in `<Delete tag>` | It is deleted with its snapshot copy; actors started from it and not suspended since become unrecoverable |
| New or edit an egress policy | `n` / `e` in its view | (on an actor) | save a changed manifest in your editor | The policy is created or replaced; a running actor's DNS follows within about 5 seconds |
| Delete an egress policy | `ctrl+d` in its view | (on an actor with one) | type the actor's name in `<Delete egress policy>` | The egress gateway denies all of the actor's outbound traffic |
| New or edit an access policy | `n` / `e` in its view | (on an atespace, or `:access`) | save a changed manifest in your editor | The policy is created or replaced as a whole; it applies from the next call |
| Delete an access policy | `ctrl+d` in its view | (on an atespace with one; never the global one) | type the atespace's name in `<Delete access policy>` | The roles it granted in the atespace are gone from the members' next call |
| Port forward | `shift+f` | any state | `enter` in `<Port forward>` | Local listeners open; each connection reaches the actor through the router, which resumes a suspended actor |

Suspend, resume and revert each run to completion inside one call to the
server, so kates waits up to five minutes for them and shows the action as in
progress meanwhile. If a resume is interrupted (kates was closed, the
connection dropped) the actor stays RESUMING; press `r` on it again and the
server carries on from the step it had reached.

Pressing a key for an actor in the wrong state explains why instead, for
example `resume needs a suspended actor (frontend-0 is RUNNING)`. A suspended
actor that has no node-local snapshot is already at its durable snapshot, so
the server refuses to revert it and kates shows its reason. If the actor
changed between the last refresh and your keypress, the server rejects the
call and kates says `<atespace>/<name> changed since the last refresh; try
again`. A failure names the actor too, for example
`support/frontend-0: denied: missing can_suspend`, and stays on the notice
row until you press a key. After any action kates refreshes at once, and
every 500 ms while actors are changing state.

**What scaling up does to your cluster.** It changes `spec.replicas`
of a WorkerPool through the Kubernetes scale subresource
(`workerpools/scale`), using your kubeconfig identity, not the Substrate
token: it needs `list` on `workerpools.ate.dev` and `get` and `update` (or
`patch`) on `workerpools/scale`. kates reads the scale first, refuses if
the desired count is no longer the one the dialog showed, and sends the
update with the resourceVersion it read, so a change made in between is
rejected rather than overwritten. It sets at most 1000 workers. If the pool
is managed by Helm or a GitOps controller, that tool may set the replica
count back.

**What scaling down and deleting a worker do to your cluster.** A
WorkerPool runs its workers as the pods of a Deployment, so deleting only a
pod would make the Deployment start a replacement, and lowering
`spec.replicas` alone lets Kubernetes choose which pods go. kates instead,
with your kubeconfig identity and not the Substrate token, for the pods the
dialog named (one, for `ctrl+d`):

1. reads each pod and checks that it is not already terminating, carries
   the pool's `ate.dev/worker-pool` label and is controlled by a ReplicaSet
   of the pool's Deployment, the same ReplicaSet for all of them (if they
   belong to two, the pool is being rolled out and kates refuses);
2. reads the pool's scale and refuses if its desired count is no longer the
   one the dialog showed;
3. sets each pod's `controller.kubernetes.io/pod-deletion-cost` annotation
   to the lowest value (`-2147483648`), in turn, with a merge patch that
   touches only that annotation, so the ReplicaSet removes those pods first;
4. lowers the WorkerPool's `spec.replicas` by the number of pods through
   the scale subresource, with the resourceVersion it read in step 2.

If Kubernetes refuses step 3 or 4, kates puts every annotation it set back
as it was and says the pool was not changed (and names any pod whose
annotation it could not put back); if the outcome of step 4 is unknown (a
timeout), it leaves the annotations and says to refresh. The pods then
terminate: the Substrate controller marks their workers `DRAINING`, so
nothing new is placed on them, and deletes each worker once its pod is
gone. Besides what scaling up needs, it needs `get` and `patch` on `pods`
in the pool's namespace.

kates removes a worker only when it holds no actor, both in the view when
you press the key and in fresh listings after you type the name, and only
after you type the name. The limits, plainly:

- Kubernetes removes unscheduled, pending and not-ready pods before it
  looks at the deletion cost. If another pod of the pool is in one of those
  states, Kubernetes may remove that pod instead; a pod you chose then
  stays, with its annotation, and is the first to go at the next
  scale-down, by kates or anyone else.
- An actor placed on a worker in the instant between kates's last check
  and the pod terminating would end up `CRASHED` when the worker is
  deleted. It can be recovered with revert and resume, back to its last
  snapshot.
- If the pool is managed by Helm or a GitOps controller, that tool may set
  the replica count back, and new workers start.

**What resizing a pool's workers does to your cluster.** kates reads the
WorkerPool, refuses if its CPU and memory values are no longer the ones
the dialog showed, and sends one JSON merge patch that sets each changed
value under `spec.template.resources.requests` and `.limits` (or removes
it, with `null`), leaving every other key there, such as extended
resources, and every other template field alone. The patch carries the
resourceVersion it read, so a change made in between is rejected. It needs
`get` and `patch` on `workerpools.ate.dev` in the pool's namespace, with
your kubeconfig identity. The Substrate controller copies the values to
the worker container of the pool's Deployment, which then replaces every
worker pod: none extra is started first (`maxSurge` 0) and at most 10% of
the desired count, rounded up and at least one, is stopped at a time. Each
worker pod has up to 60 minutes to stop; the worker sends its actors
`SIGTERM` and kills them after 30 minutes, draining does not suspend them,
and an actor still on a worker whose pod is gone becomes `CRASHED`. Suspend
the actors you want to keep first. If the pool is managed by Helm or a
GitOps controller, that tool may set the values back, which replaces the
workers again.

**Bulk suspend.** `space` marks the selected actor; the header's `Actors:`
line shows `N marked`. With marks set, `ctrl+s` acts on the marked actors that are
visible on the current screen, after its filter and any worker limit, and
only on those that are RUNNING. Marked actors that are hidden are left out,
and the dialog says so: `Suspend 3 actors? (2 marked actors are hidden and not
included) [y/N]`. If every mark is hidden, nothing happens and kates tells you
to clear the filter or press `esc` to clear marks. Actors that suspend are
unmarked; those that fail stay marked so you can retry, and the notice lists
each failure. Revert never acts on marks. Changing the atespace scope clears
all marks.

**Read-only mode.** `--readonly` disables suspend, resume, revert, bulk
suspend, edit, scaling and resizing pools, deleting a worker, creating and
deleting actors, templates, atespaces and tags, and publishing a tag: their hints are dimmed, as is `<space> Mark`, since marks
only serve bulk suspend; the keys answer `read-only mode`, and the header
shows `[RO]` (`🔒 readonly` in the one-line header). It is also enforced
below the UI: in read-only mode the client kates uses refuses suspend,
resume, revert, update, every create and delete and publishing itself,
without calling ate-api, and the pool
source refuses to scale or resize a pool or delete a worker without calling Kubernetes. Everything else
works, including the YAML and logs views.

**Counts.** When the Floor draws a group of actors as a count (a collapsed
shelf row, or a worker box in count mode) and that count is selected, no
single actor is selected: `ctrl+s`, `r`, `v`, `space`, `l`, `y`, `e` and bulk
suspend are refused with `<N> actors here; press enter to list and pick one`, and
their hints are dimmed. Marked actors inside a count are not visible, so a
bulk suspend leaves them out and the dialog says how many it left out. Press
`enter` to list the group and act on the actor you pick. When no actor is
drawn at all, the same keys do nothing. `a`, `w`, `t`, `s` and `o` always
navigate.

Nothing that discards state happens on a single keypress: revert and every
delete need the object's name typed in full.
Deleting a worker needs its pod's name typed in full, scaling a pool down
or resizing its workers needs the pool's name typed in full, and a worker
is never removed while it holds an actor.

## Logs

The logs view reads the log of the worker pod the actor runs on, through the
Kubernetes API, as `kubectl ate logs actor` does. A worker pod's log carries
every actor on it, so kates keeps only the JSON records labelled with this
actor's name and atespace, and of those the ones its source and container
select (`shift+s`, `shift+n`): by default every container's output and the
lifecycle events, but not the `_sandbox` diagnostics container.
Each line shows its container and the record's message, or the record itself
when it has no message, and its time with `t`. Escape sequences and control
characters are removed before anything is drawn.

- The stream starts with the last 200 lines, then follows. With a time range
  (`2`–`6`) it starts from that long ago instead (`sinceSeconds`, at most
  10000 lines of the worker pod's log, which holds every actor on it).
- While following, kates checks every 2 s where the actor runs. If it moves to
  another pod, the stream follows it.
- When the actor stops running, the stream ends with a red `log stream ended:`
  line saying why, and the view keeps what it has. When the actor is running
  again, the stream restarts after a `— stream restarted —` line. `esc` then
  `l` restarts it by hand.
- If the pod log cannot be opened three times in a row, the stream ends with
  the reason.
- The view keeps the newest 2,000 lines. A line longer than 4 KB is cut and
  ends with `…`; a line longer than 1 MiB is skipped.
- Logs need a RUNNING actor: `l` on any other answers why, for example
  `logs need a running actor (archive-0 is SUSPENDED)`, and an actor that
  stops while its view is open shows the same line until it has logs.

## kates doctor

`kates doctor` runs a short checklist with the same connection flags as
`kates`, prints one line per check and exits. It never prints a token. It
makes no changes through ate-api. Connecting may mint a ServiceAccount token
and open a port-forward, exactly as kates and kubectl ate do. Against the
demo:

```sh
kates doctor --demo
```

```text
✔ kube context       demo
✔ ate-api reachable  responding
✔ identity           demo
✔ list atespaces     2 atespaces
✔ list actors        14 actors
✔ list workers       3 workers
✔ worker metrics     3 of 3 worker pods measured
✔ worker pools       1 pool

log access is verified when you open an actor's logs.
suspend, resume, revert, pool scaling and resizing, create, update, delete, publish and port-forward permissions cannot be checked without trying them.
```

With `--preview`, a last line says so: `✔ preview            on: every call
sends Ate-Preview-Allowed: true`.

How to read it:

| Check | ✔ means | ✖ usually means |
|---|---|---|
| kube context | the kubeconfig loaded; the detail is the context in use | the context or kubeconfig is wrong |
| ate-api reachable | ate-api answered | the port-forward, trust bundle or dial failed, or every call was unavailable |
| identity | the identity in use (never the token) | the token could not be read or minted, or ate-api rejected it |
| list atespaces / actors / workers | how many the identity can see | `missing <permission>`, or the error |
| worker metrics | how many worker pods have live usage | the metrics API is not installed or not readable; usage shows `—` in the UI |
| worker pools | how many WorkerPools your kubeconfig identity can list | a note, never a failure: shown with `•` and the reason (`missing list workerpools.ate.dev`, the CRD is not installed), followed by `workers cannot be added` |

An identity that can see only one atespace should run doctor scoped to it,
the way it runs kates:

```sh
kates doctor -a support --demo
```

```text
✔ list actors        8 actors in support
```

If the connection cannot be opened, doctor prints only the check that failed,
with a one-line reason. It exits `1` when the UI would have nothing to show:
without `-a`, when neither atespaces nor actors can be listed; with `-a`, when
actors cannot be listed in that atespace (a denied `list atespaces` is still
shown as ✖ but does not fail the run). Otherwise it exits `0`, even if some
checks failed. Log access is not checked, because it needs a specific
running actor's pod; you find out when you open an actor's logs.

## Troubleshooting

| Symptom | Cause | Fix |
|---|---|---|
| `actors unavailable — try -a <atespace> or :atespace <name> · permission denied (can_list_actors)` | Listing actors in all atespaces needs a global viewer | Use `-a <atespace>` (or `:atespace <name>`) for an atespace you can view, or ask for global viewer |
| `actors unavailable: <other reason>` on the Pulse, the Floor or actor table | The actor list call failed for that reason, for example an atespace that does not exist after `:atespace <name>` | Act on the reason shown; check the name with `:atespaces` |
| Status shows `access denied` | Every ate-api list call (atespaces, actors, workers) was denied: the identity can see nothing in this scope | Scope to an atespace you can view with `-a` or `:atespace`, use `--token-file` with your own identity, or ask for viewer access; `kates doctor` lists what is missing |
| Status shows `version mismatch (built for v1.0.1)` | ate-api does not know a call kates makes: the server runs another Substrate release | Use a kates built for the server's release (see [Compatibility](#compatibility)) |
| `read bearer token file "<path>": no such file or directory` (or `… is empty`) at start | `--token-file` names a file that is missing or empty | Check the path; kates reads the file once at start and stops before connecting |
| `workers hidden: permission denied (can_list_workers)` on the Floor | Listing workers needs a global viewer | Boxes still appear for workers your actors run on; ask for global viewer to see all workers and their capacity |
| `denied: missing can_suspend` after `ctrl+s` (or `can_resume`, `can_revert`, `can_update`) | Mutations need editor on the actor's atespace | Ask for editor on that atespace, or use `--readonly` to avoid trying |
| Status shows `token expired or rejected` | ate-api rejected the token: a token file holds an expired token, a stdin token expired, or the default token could not be renewed | Refresh the token file (kates reads it on every call), restart with a new stdin token, or check that you can still create `serviceaccounts/token` for `ate-client`. `kates doctor` shows the server's reason |
| Status shows `stale 40s` | The latest refresh of some part failed, or no refresh has come back for three refresh intervals (a refresh gives up after 30 s); the data is as old as shown | Usually transient; it clears on the next successful refresh. Check the table's message for the reason |
| Status shows `disconnected` | Three refreshes in a row in which every ate-api call failed because ate-api could not be reached (unavailable or timed out). Denied calls, a rejected token or a version mismatch show their own status instead | The port-forward is being re-established or ate-api is down. Wait, or run `kates doctor` |
| No worker boxes | No workers are registered, workers cannot be listed and no listed actor is placed on one, or the first refresh has not arrived | Check the worker table (`:workers`) for its message, or run `kates doctor` |
| No atespace shortcuts in the header | Atespaces cannot be listed | Use `:atespace <name>` or `-a`; ask for global viewer to list atespaces |
| Logs view stays at `waiting for logs…` | The actor has written nothing since the stream opened, or writes lines that are not JSON records labelled with its name | Check the actor's own logging; only labelled JSON records are the actor's |
| Logs end with `cannot read logs of pod …` | No permission to get `pods/log` in the worker namespace, or the pod went away | Ask for `get` on `pods/log` there; press `esc`, then `l` to retry |
| `templates unavailable: permission denied (can_list_actor_templates)` | The identity may not list templates in this scope | Scope to an atespace you can view, or ask for viewer access; nothing else is affected |
| `e` does nothing visible, or the editor returns at once with `edit cancelled: no changes` | The editor did not wait for the file to be closed, or exited with an error | Set `VISUAL` or `EDITOR` to an editor that waits, for example `code -w` or `subl -w` |
| `<atespace>/<name> changed since the last refresh; try again` after an edit | The actor changed (for example its state) while you were editing; `metadata.version` no longer matches | Press `e` again to edit the current record |
| `pools unavailable: listing workerpools.ate.dev is forbidden` | Your kubeconfig identity may not list WorkerPools cluster-wide, nor in `ate-system` and the worker namespaces | Ask for `list` on `workerpools.ate.dev`; nothing else is affected |
| `pools unavailable: the WorkerPool resource (workerpools.ate.dev) is not installed` | The cluster has no WorkerPool CRD, or the kube context points at another cluster | Check `--context`; pools need the Substrate CRDs |
| `ate-system/pool-a: scaling workerpools.ate.dev in ate-system is forbidden` after `+` or `-` | Scaling needs `get` and `update` on `workerpools/scale` | Ask for that permission in the pool's namespace |
| `ate-system/pool-a: patching pods in ate-system is forbidden; …` after `-` | Scaling down needs `get` and `patch` on `pods` too | Ask for that permission in the pool's namespace |
| `ate-system/pool-a: patching workerpools.ate.dev in ate-system is forbidden` after `e` | Resizing needs `get` and `patch` on `workerpools.ate.dev` | Ask for that permission in the pool's namespace |
| `ate-system/pool-a has 0 empty workers; removing 1 needs 1 (suspend actors first)` | Every worker of the pool holds an actor, or has not registered | Suspend actors on a worker first, or delete a chosen empty worker with `ctrl+d` |
| A new worker does not appear | Its pod has not started or registered yet, or a Helm/GitOps controller set the replica count back | Check the pool's `READY` column and the pod; check who manages the WorkerPool |
| `USAGE` shows `—` | The metrics API is not installed or not readable in the worker namespace, or no reading yet (metrics refresh every 10 s) | Install metrics-server, or ask for `list` on `pods.metrics.k8s.io` there |
| One-line header instead of the full one | The terminal is smaller than 80 columns by 24 rows | Enlarge the window to 80×24 or more |
| `terminal too small (need 60x12)` | The terminal is smaller than 60 columns by 12 rows | Enlarge the window |
| Boxes and glyphs show as `?` or garbage | The terminal or locale is not UTF-8 | Use a UTF-8 locale (for example `LANG=en_US.UTF-8`) and a font with box-drawing characters |
| `failed to load kubeconfig` | The context or file does not exist | Check `--context` and `--kubeconfig` |
| `no live ClusterTrustBundle found for signer …` | The cluster has no live servicedns trust bundle, or you cannot list them | Check the Substrate install, and that you can list `clustertrustbundles` |
| `no ready api pods in ate-system` | ate-api is not running, or it is installed elsewhere | Check the install; set `ATE_NAMESPACE` / `ATE_API_SERVICE_NAME` for a non-default layout |
| Cluster login prompt needed, or the cluster credential expired mid-session (Kubernetes calls fail: logs, usage, port-forward re-forwards, token renewal) | The kubeconfig credential plugin wants to prompt, and kates does not let it read the terminal | Quit kates, run any `kubectl` command to log in again, then restart kates. The failing call shows the error (for example in the logs view); `--debug-log` also captures what the plugin writes to stderr |
| You need to see what the Kubernetes or gRPC client is doing | kates discards their logs so they cannot draw over the UI | Run with `--debug-log /tmp/kates.log` and read that file; kates writes no token to it |

## FAQ

**Is it safe to point at production?**
kates only reads until you press an action key. Scaling a pool up needs a
count confirmed in a dialog, and the pool's name typed for more than 10;
scaling down needs the pool's name typed and removes only workers that hold
no actor; resizing a pool's workers needs the pool's name typed, after a
dialog that says every worker will be replaced. Suspend needs `y` in a
dialog, revert needs the actor's name typed in full, an edit is sent only
when you save a changed file and the server checks it against the version
you read, and resume, the one action without a confirmation, discards
nothing. Bulk suspend never touches
marked actors you cannot see on the screen. ate-api still checks every call
against your identity's permissions. If you only want to look, start with
`--readonly`, which disables suspend, resume, revert, bulk suspend, edit,
scaling and resizing pools and deleting a worker.

**What identity does it use?**
Without `--token-file`, the shared ServiceAccount
`system:serviceaccount:ate-system:ate-client`, with a one-hour token minted
through your kubeconfig and renewed before it expires, exactly as
`kubectl ate` does. With `--token-file`, whatever identity that token
belongs to. The header's `Identity:` line always says which.

**Does it store anything?**
No. kates keeps everything in memory. An edit is written to a private (mode
0600) temporary file for your editor, deleted as soon as the editor exits. Without `--debug-log`, what the client
libraries write to stderr during the session goes to a private (mode 0600)
temporary file that is deleted the moment it is created, so it disappears
when kates exits; it is shown only if the UI crashes. With `--debug-log`,
that output goes to the file you name. Tokens are never written or logged.

**Why does `kates doctor` mint a token?**
Doctor connects exactly the way kates does, so it can tell you whether kates
would work. Without `--token-file` that means minting a token for the shared
ServiceAccount, and, without `--endpoint`, opening a port-forward. It makes
no changes through ate-api.

**Can I use it without a kubeconfig?**
Only in demo mode. Even with `--endpoint` and `--token-file`, kates reads the
cluster's `ClusterTrustBundle` objects through the Kubernetes API to verify
ate-api's certificate, and the logs view and live usage also come from the
Kubernetes API. `kates --demo` and `kates doctor --demo` need nothing.

**What happens if my token expires?**
The status shows `token expired or rejected` and the screen keeps its last
data, marked stale. The default minted token is renewed automatically before
it expires. A token file is read again for every call, so refreshing the
file fixes it without a restart. A token read from standard input cannot be
refreshed; restart kates with a new one.

**Does it work with pre-1.0 Substrate?**
No. kates is built against Agent Substrate v1.0.1 exactly and does no runtime
version negotiation. If the server does not know a call, the status shows
`version mismatch (built for v1.0.1)` and the affected part says
`server does not support this call; kates was built for Substrate v1.0.1`.
See [Compatibility](#compatibility) for building against another release.

**Why no `-o json`?**
kates is an interactive tool; scripts are better served by `kubectl ate`,
which already has machine-readable output. Keeping kates interactive-only
keeps it small and its safety rules simple.

## Compatibility

kates is built for **Agent Substrate v1.0.1** exactly: `go.mod` requires
`go.ate.dev/substrate v1.0.1`, and that version is compiled in, shown by
`kates version`, in the header and in the help dialog. There is no runtime
negotiation, so client and server must match. If the server does not know a
call, kates says
`server does not support this call; kates was built for Substrate v1.0.1`.

To build for a newer Substrate release, bump the dependency, update the
`Substrate` constant in `internal/version/version.go`, fix what the compiler
and tests report, and rebuild. For example, for a v1.1.0 release:

```sh
go get go.ate.dev/substrate@v1.1.0
go mod tidy
go test ./...
make build
```

All use of the generated API types is confined to
`internal/substrate/grpcclient`, so the change stays small.

kates builds against the stock `k8s.io/apimachinery` release, whereas
upstream Substrate pins a patched build of it with a `replace` directive.
kates uses only the stable client APIs, so the stock release is enough.

## How it works

```text
            ate-api (gRPC, TLS + bearer token)        Kubernetes API
                 │                                     │          │
                 │ port-forward or --endpoint          │ pod logs │ pod metrics, WorkerPools
                 ▼                                     ▼          ▼
     internal/substrate/grpcclient            internal/kube (logs, metrics, pools)
                 │  substrate.Client                   │  substrate.LogSource
                 │                                     │  substrate.MetricsSource
                 │                                     │  substrate.PoolSource
                 ▼                                     │
         substrate.Poller ◄────────────────────────────┤ (metrics, pools)
                 │  every 2 s (500 ms while actors change)
                 ▼
         substrate.View   (immutable snapshot: each part with its own error and time)
                 │
                 ▼
             internal/ui  (header, panel, Pulse, Floor, tables, views, dialogs) ◄── log stream (substrate.LogSource)
```

```text
cmd/kates/                    flags, subcommands, doctor, wiring
internal/conn/                kubeconfig, trust bundles, port-forward, token source, gRPC dial
internal/substrate/           domain model, Client/MetricsSource/LogSource interfaces, poller, views, history
internal/substrate/grpcclient the v1 gRPC client: the only package that uses generated types
internal/kube/                actor log streaming, worker pod metrics, WorkerPools (list, scale up and down, resources, YAML)
internal/demo/                simulated cluster for --demo and tests
internal/ui/                  Bubble Tea app: frame, Pulse, Floor, tables, YAML/logs views, edit, dialogs, command bar, help, theme
internal/version/             build version and the Substrate version
hack/shots/                   renders the README screenshots from the demo cluster
```

Each refresh, the poller calls ate-api for atespaces, actors and workers in
parallel (and, every 10 s and on a scope change, actor templates and the
metrics API; every 10 s and right after a pool is scaled or resized, WorkerPools) and
builds a new immutable `View`.
A refresh gives up on any call still running after 30 s (each namespace's
metrics after 5 s), and a listing stops with an error if the server repeats
a page token or sends more than 1,000 pages.
A part that fails keeps its last good data, marked with the error and the
time it was fetched, so the UI can say what is stale instead of showing it as
current. The UI only ever reads views and calls the interfaces in
`internal/substrate`; it imports neither gRPC nor client-go. That is what
lets the same UI run against the demo cluster, against test fakes, and
against a real cluster, and keeps the API version coupling in one place.

Each new `View` is also fed once to `substrate.History`, which samples the
counts and usage the Pulse graphs and diffs consecutive actor lists into the
recent changes feed. It lives in memory only, bounded to 120 samples per
series and 200 changes, and is reset when the scope changes.

## Development

```sh
make test          # go test ./...
make lint          # go vet ./...
make screenshots   # regenerate docs/images from the demo cluster
gofmt -l .         # lists files that need formatting
```

No test needs a cluster. The UI and poller tests run against the simulated
cluster in `internal/demo` with a fixed clock and seed; the gRPC client is
tested against an in-process fake server; the connection, log and metrics
code is tested with client-go's fake clientsets. Run the race detector before
sending a change:

```sh
go test -race -count=1 ./...
```

For UI work, `./bin/kates --demo` gives a cluster where actors change state
on their own and every action works. The demo is deterministic for a given
seed, which is what the tests use.

**Screenshots.** The images in this README are generated, not captured by
hand. `make screenshots` runs `hack/shots`, which drives the real UI with
`ui.Snapshot` (no terminal, no timers) against the demo cluster with a fixed
seed and a fixed clock, turns each frame's ANSI output into an SVG of a
terminal window, and writes `docs/images/<name>.svg`. It then converts each
SVG to a PNG at 2x with `rsvg-convert` when that is on `PATH`, and says it
skipped the step otherwise. The doctor image is the output of
`kates doctor --demo`. Because the seed and clock are fixed, every frame is
byte-identical from run to run (a test checks this), so regenerating after a
UI change shows exactly what changed. The README links the PNGs; the SVGs
are their source.

The UI and domain packages must not depend on gRPC, the generated API or
client-go. This prints nothing when the boundary holds:

```sh
go list -deps ./internal/ui ./internal/substrate ./internal/demo | grep -E 'google.golang.org/grpc|ateapi|client-go|k8s.io/metrics'
```

## Roadmap

**Phase 2:**

- Changing an actor's template or worker selector from a form (`e` edits
  its YAML today).

**Later, not designed yet:**

- A pulse feed of state changes.
- Worker drain (in the API, not in `kubectl ate`).
- Themes and custom key bindings.
- A mode for users without Kubernetes access.

## Suggested GitHub topics

`kubernetes` · `tui` · `terminal` · `cli` · `golang` · `bubbletea` · `agents` · `agent-substrate` · `k9s` · `devops`

## Acknowledgements and licence

kates adapts code from [Agent Substrate](https://github.com/agent-substrate/substrate)
(module `go.ate.dev/substrate`, Apache License 2.0): the connection code in
`internal/conn` and the log and metrics code in `internal/kube` follow
`kubectl ate`. Adapted files keep the upstream licence header and say that
they were modified; see [`NOTICE`](NOTICE).

The interface is inspired by k9s.

kates is licensed under the [Apache License 2.0](LICENSE).
