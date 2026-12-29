# Decision records

Why Terminal Dungeon is built the way it is. Each file covers one decision: the situation, what we chose, what we turned down and what it costs us. Prices are what AWS listed at the time.

A record isn't rewritten when we change our minds. A new one replaces it, and the old one links to it.

| | Decision | Date |
|---|---|---|
| [1](0001-one-small-server.md) | Run the live game on one small server | 2026-12-27 |
| [2](0002-managed-database.md) | Keep the data in a managed database | 2026-12-27 |
| [3](0003-migrations-as-a-deploy-step.md) | Change the database with numbered migrations, before the deploy | 2026-12-27 |
| [4](0004-cognito-for-accounts.md) | Let Amazon Cognito handle accounts | 2026-12-27 |
| [5](0005-sessions-in-the-database.md) | Keep login sessions in the database | 2026-12-27 |
| [6](0006-count-achievements-in-the-game-loop.md) | Count achievements inside the game loop | 2026-12-27 |
| [7](0007-announcements-written-by-claude.md) | Let Claude write announcements, but never depend on it | 2026-12-28 |
| [8](0008-servers-pass-players-on.md) | Servers pass players on to the right server | 2026-12-28 |
| [9](0009-bigger-servers-on-demand.md) | Start the load balancer and bigger servers only on demand | 2026-12-28 |
| [10](0010-switch-servers-by-health-check.md) | Switch to the bigger servers by health check, not by DNS | 2026-12-28 |
| [11](0011-offline-page-in-the-browser.md) | Keep the offline page in the browser | 2026-12-29 |
