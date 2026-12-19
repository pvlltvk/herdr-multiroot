package adapter

import (
	"encoding/json"
	"strings"
)

// ompExtensionSource forwards omp's events to `<self> hook omp <state> <id>`
// and holds no logic of its own: the binary checks herdr's version, numbers
// the reports and builds the resume command. A herdr registration made
// before omp runs is dropped, so it has to come from inside omp. The
// reports are spawned one after the other, since the binary numbers them by
// the clock and two at once could be taken in the wrong order. Without
// HERDR_PANE_ID, or in a session without a UI (omp's own subagents), it
// does nothing.
const ompExtensionSource = `import { spawn } from "node:child_process";

const self = __SELF__;

export default function (pi) {
  if (!process.env.HERDR_PANE_ID) return;
  let active = false;
  let blocked = 0;
  let queue = Promise.resolve();

  const report = (ctx) => {
    if (!ctx.hasUI) return;
    const id = ctx.sessionManager.getSessionId();
    const state = blocked > 0 ? "blocked" : active ? "working" : "idle";
    queue = queue.then(() => new Promise((resolve) => {
      try {
        const child = spawn(self, ["hook", "omp", state, id], { stdio: "ignore", detached: true, timeout: 15000 });
        child.on("error", resolve);
        child.on("exit", resolve);
        child.unref();
      } catch {
        resolve();
      }
    }));
  };

  pi.on("session_start", (_event, ctx) => report(ctx));
  pi.on("session_switch", (_event, ctx) => {
    active = false;
    blocked = 0;
    report(ctx);
  });
  pi.on("agent_start", (_event, ctx) => {
    active = true;
    report(ctx);
  });
  pi.on("agent_end", (event, ctx) => {
    if (event?.willContinue) return;
    active = false;
    report(ctx);
  });
  pi.on("tool_approval_requested", (_event, ctx) => {
    blocked++;
    report(ctx);
  });
  pi.on("tool_approval_resolved", (_event, ctx) => {
    blocked = Math.max(0, blocked - 1);
    report(ctx);
  });
}
`

func ompExtension(self string) []byte {
	quoted, err := json.Marshal(self)
	if err != nil {
		panic(err) // a string
	}
	return []byte(strings.Replace(ompExtensionSource, "__SELF__", string(quoted), 1))
}
