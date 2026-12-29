# 6. Count achievements inside the game loop

2026-12-27 · [PR #24](https://github.com/ddraganov95/terminal-dungeon/pull/24)

## Situation

Kills were put in a queue, and a second goroutine counted them towards achievements. If a player left right after a kill, their progress was saved before the kill was counted, so it was lost.

## Decision

The game loop counts the kill itself, at the moment it happens. There is no queue and no second goroutine. Saving to the database still happens in the background.

## What we turned down

- **Keeping the queue and emptying it before each save.** We built this first. It worked, but it needed another channel and another lock just to know that nothing was half counted.

## What it costs us

- About 2 µs more work in the game loop for each kill. A tick has 30,000 µs.

The queue was there to keep the loop fast, but we had never measured whether it needed that. The simpler version fixed the bug and removed code.
