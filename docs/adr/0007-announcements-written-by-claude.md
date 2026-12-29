# 7. Let Claude write announcements, but never depend on it

2026-12-28 · [PR #32](https://github.com/ddraganov95/terminal-dungeon/pull/32), [PR #33](https://github.com/ddraganov95/terminal-dungeon/pull/33)

## Situation

Some achievements are announced to everyone in chat. The same sentence every time gets dull, so we wanted Claude to write a new one. An AI service can be slow, down, out of credit, or answer with something that doesn't fit.

## Decision

- Claude Haiku 5.5 writes the line. It is the small, fast model: an announcement should appear right after the achievement, not when everyone has moved on.
- The request runs in the background, so the game and the chat never wait for it.
- A line is used only if it names the player, fits the chat and is a single line.
- Otherwise, or after 5 seconds, players get one of five standby messages. Without an API key they always do, so local work and tests are free.
- The server that runs the game asks once and sends the finished line to all servers.
- Claude gets the player's name and the achievement, nothing else.

## What we turned down

- **A bigger model.** It would be slower and cost more: by our estimate, 1,000 lines cost about $0.05 with Haiku and $6 with Opus. One short joke doesn't need it.
- **Announcing from a database trigger**, as before. Every server heard it, so each would have paid for its own, different joke.

## What it costs us

- Real money for every announcement, though very little: about $0.05 for 1,000. It is paid from prepaid credit, and when that runs out, players get the standby messages.
- One more library, and a key to look after.
- If the server stops right after saving an achievement, the player keeps it but nobody sees the announcement.
