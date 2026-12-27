const byId = (id) => document.getElementById(id);

window.addEventListener("DOMContentLoaded", verifySessionAndRoute);

// Ensures session is re-checked when navigating back/forward from browser cache
window.addEventListener("pageshow", (event) => {
    if (event.persisted) verifySessionAndRoute();
});

async function verifySessionAndRoute() {
    try {
        const response = await fetch("/api/auth/me");
        if (response.status === 401 || response.status === 403) {
            window.location.href = "/";
        } else if (response.ok && !(await response.json()).player_id) {
            window.location.href = "/name.html"; // first login
        } else if (response.status >= 500) {
            window.location.href = "/offline.html";
        }
    } catch (error) {
        console.error("Server unreachable:", error);
        window.location.href = "/offline.html";
    }
}

document.addEventListener('DOMContentLoaded', () => {
    const errorLabel = byId('error-label');
    errorLabel.textContent = new URLSearchParams(window.location.search).get('error') ?? '';

    byId('btn-logout').addEventListener('click', async () => {
        try {
            const res = await fetch('/api/auth/logout', { method: 'POST' });
            // 401: the session is already gone
            if (!res.ok && res.status !== 401) throw new Error(await res.text());
            window.location.href = res.ok ? (await res.json()).redirect : '/';
        } catch (err) {
            console.error('Logout failed:', err);
            errorLabel.textContent = 'Could not log out. Please try again.';
        }
    });

    // ==========================================
    // TAB NAVIGATION
    // ==========================================
    const tabLoaders = {
        'tab-profile': loadProfileTab,
        'tab-achievements': loadAchievementsTab,
        'tab-leaderboard': () => loadLeaderboard('/api/users/me/leaderboard'),
        'tab-configuration': loadConfigurationTab,
    };
    setupTabs('.tab-btn', '.tab-content', 'data-tab', async (tabId) => {
        const load = tabLoaders[tabId];
        if (!load) return;
        delete tabLoaders[tabId];
        try {
            await load(byId(tabId));
        } catch (err) {
            console.error(`Loading ${tabId} failed:`, err);
            byId(tabId).innerHTML = '<p class="profile-error">Failed to load this tab.</p>';
            tabLoaders[tabId] = load; // try again on the next click
        }
    });

    byId('btn-leaderboard-prev').addEventListener('click', () => loadLeaderboard(`/api/leaderboard?page=${currentLeaderboardPage - 1}`));
    byId('btn-leaderboard-next').addEventListener('click', () => loadLeaderboard(`/api/leaderboard?page=${currentLeaderboardPage + 1}`));
    byId('leaderboard-my-tbody').addEventListener('click', () => loadLeaderboard('/api/users/me/leaderboard'));

    // ==========================================
    // GAME CREATION & JOIN
    // ==========================================
    async function enterGame(url, refusedMessage, failedMessage) {
        errorLabel.textContent = "";
        try {
            const res = await fetch(url, { method: 'POST' });
            if (!res.ok) {
                errorLabel.textContent = (await res.text()).trim() || refusedMessage;
                return;
            }
            window.location.href = (await res.json()).redirect_url;
        } catch (err) {
            errorLabel.textContent = failedMessage;
        }
    }

    byId('btn-start').addEventListener('click', () => enterGame('/api/games', "Failed to start game.", "Server error while creating game."));
    byId('btn-join').addEventListener('click', () => {
        const gameId = byId('game-id-input').value.trim();
        if (!gameId) {
            errorLabel.textContent = "Please paste a Game ID.";
            return;
        }
        enterGame(`/api/games/${encodeURIComponent(gameId)}/join`, "Failed to join game.", "Failed to join game.");
    });

    // ==========================================
    // GLOBAL CHAT WEBSOCKET
    // ==========================================
    const chatBox = byId('chat-box');
    const chatInput = byId('chat-input');
    const protocol = location.protocol === "https:" ? "wss:" : "ws:";
    const chatSocket = new WebSocket(`${protocol}//${window.location.host}/ws/global-chat`);

    chatSocket.onmessage = (event) => {
        const msgDiv = document.createElement('div');
        msgDiv.textContent = event.data;
        chatBox.appendChild(msgDiv);
        chatBox.scrollTop = chatBox.scrollHeight;
    };

    function sendChatMessage() {
        const text = chatInput.value.trim();
        if (text && chatSocket.readyState === WebSocket.OPEN) {
            chatSocket.send(text);
            chatInput.value = '';
        }
    }

    byId('btn-send-chat').addEventListener('click', sendChatMessage);
    chatInput.addEventListener('keydown', (e) => {
        if (e.key === 'Enter') sendChatMessage();
    });
});

// setupTabs makes each button show the content whose ID is in the attribute.
function setupTabs(buttonSelector, contentSelector, attribute, onOpen = () => {}) {
    const buttons = document.querySelectorAll(buttonSelector);
    const contents = document.querySelectorAll(contentSelector);
    buttons.forEach(btn => btn.addEventListener('click', () => {
        const target = btn.getAttribute(attribute);
        buttons.forEach(b => b.classList.toggle('active', b === btn));
        contents.forEach(c => c.classList.toggle('active', c.id === target));
        onOpen(target);
    }));
}

async function fetchOK(url) {
    const res = await fetch(url);
    if (res.status === 401 || res.status === 403) window.location.href = '/';
    if (!res.ok) throw new Error(`${url} failed: ${res.status}`);
    return res;
}

// fetchCached returns what game.js saved after the last game, or asks the server.
async function fetchCached(key, url) {
    let data = getCachedJSON(key);
    if (!data) {
        data = await (await fetchOK(url)).json();
        localStorage.setItem(key, JSON.stringify(data));
    }
    return data;
}

function getCachedJSON(key) {
    try {
        return JSON.parse(localStorage.getItem(key));
    } catch (e) {
        localStorage.removeItem(key);
        return null;
    }
}

// ==========================================
// PROFILE
// ==========================================
async function loadProfileTab(container) {
    container.innerHTML = await (await fetchOK('/profile.html')).text();
    const user = await fetchCached('user_stats', '/api/users/me');
    const stats = {
        'stat-player-id': user.player_id || localStorage.getItem('player_id') || '--',
        'stat-highest-level': user.highest_player_level ?? 1,
        'stat-levels': user.total_levels_completed ?? 0,
        'stat-enemies': user.total_enemies_killed ?? 0,
        'stat-xp': user.total_xp_gained ?? 0,
        'stat-damage-dealt': user.total_damage_dealt ?? 0,
        'stat-damage-taken': user.total_damage_taken ?? 0,
        'stat-deaths': user.total_deaths ?? 0,
        'stat-game-time': formatGameTime(user.total_game_time),
    };
    for (const [id, value] of Object.entries(stats)) byId(id).textContent = value;
}

function formatGameTime(totalSeconds) {
    if (!totalSeconds || totalSeconds <= 0) return '0s';
    const parts = [
        [Math.floor(totalSeconds / 86400), 'd'],
        [Math.floor((totalSeconds % 86400) / 3600), 'h'],
        [Math.floor((totalSeconds % 3600) / 60), 'm'],
        [Math.floor(totalSeconds % 60), 's'],
    ];
    return parts.filter(([n]) => n > 0).map(([n, unit]) => n + unit).join(' ');
}

// ==========================================
// ACHIEVEMENTS
// ==========================================
async function loadAchievementsTab(container) {
    container.innerHTML = await (await fetchOK('/achievements.html')).text();
    for (const ach of await fetchCached('user_achievements', '/api/users/me/achievements')) {
        const card = document.querySelector(`[data-achievement-id="${ach.code}"]`);
        if (!card) continue;

        card.classList.toggle("unlocked", ach.is_unlocked);
        card.querySelector(".achievement-icon-placeholder").textContent = ach.is_unlocked ? "✓" : "🔒";
        card.querySelector(".achievement-progress-container").style.display = ach.is_unlocked ? "none" : "block";
        if (ach.is_unlocked) continue;

        card.querySelectorAll("[data-progress-key]").forEach(item => {
            const key = item.getAttribute("data-progress-key");
            const current = ach.progress[key] ?? 0;
            const max = ach.max_progress[key] ?? parseInt(item.getAttribute("data-default-max"), 10);
            const percentage = Math.min(100, Math.floor((current / max) * 100));
            item.querySelector(".achievement-progress-bar-fill").style.width = `${percentage}%`;
            item.querySelector(".achievement-progress-text").textContent = `${current} / ${max}`;
        });
    }
}

// ==========================================
// LEADERBOARD
// ==========================================
let currentLeaderboardPage = 1;
let currentUserId = null;

async function loadLeaderboard(url) {
    const tbody = byId('leaderboard-tbody');
    try {
        const data = await (await fetchOK(url)).json();
        currentLeaderboardPage = data.CurrentPage;
        byId('leaderboard-page-indicator').textContent = `PAGE ${data.CurrentPage}`;
        byId('btn-leaderboard-prev').disabled = !data.PreviousPageAvailable;
        byId('btn-leaderboard-next').disabled = !data.NextPageAvailable;

        const me = data.CurrentUser;
        if (me?.Rank) {
            currentUserId = me.UserID;
            updateUserStatsCache(me);
            byId('leaderboard-my-tbody').innerHTML = `<tr style="cursor: pointer;" title="Click to jump to your page">${leaderboardCells(me)}</tr>`;
        } else if (me) {
            byId('leaderboard-my-tbody').innerHTML = `<tr><td colspan="3" style="text-align: center;">Guests are not ranked.</td></tr>`;
        }

        tbody.innerHTML = data.UsersOnPage.map(user => {
            const style = user.UserID === currentUserId ? ' style="background: rgba(59, 130, 246, 0.12);"' : '';
            return `<tr${style}>${leaderboardCells(user)}</tr>`;
        }).join('') || `<tr><td colspan="3" style="text-align: center;">No rankings found.</td></tr>`;
    } catch (err) {
        console.error("[Leaderboard Load Error]:", err);
        tbody.innerHTML = `<tr><td colspan="3" style="text-align:center;">Error loading leaderboard.</td></tr>`;
    }
}

function leaderboardCells(user) {
    return `<td>#${user.Rank}</td><td>${escapeHtml(user.PlayerID)}</td><td>${user.HighestScore}</td>`;
}

function escapeHtml(str) {
    return String(str).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
}

function updateUserStatsCache(currentUser) {
    const stats = getCachedJSON('user_stats') ?? {};
    stats.rank = currentUser.Rank;
    stats.highest_score = currentUser.HighestScore;
    const playerId = localStorage.getItem('player_id');
    if (playerId) stats.player_id = playerId;
    localStorage.setItem('user_stats', JSON.stringify(stats));
}

// ==========================================
// CONFIGURATION TAB MANAGEMENT
// ==========================================
let configState = { master_volume: 100, sfx_volume: 100, keybinds: {} };
let savedConfigState = structuredClone(configState);
let activeRebindBtn = null;

async function loadConfigurationTab(container) {
    container.innerHTML = await (await fetchOK('configuration.html')).text();
    try {
        const res = await fetch('/api/users/me/config');
        if (res.ok) {
            const serverConfig = await res.json();
            configState = { ...configState, ...serverConfig, keybinds: serverConfig.keybinds ?? {} };
            savedConfigState = structuredClone(configState);
        }
    } catch (e) {
        console.warn("Using default config state:", e);
    }
    syncConfigUI();
    setupTabs('.config-subtab-btn', '.config-subcontent', 'data-subtab');

    for (const name of ['master', 'sfx']) {
        byId(`${name}-volume`).addEventListener('input', (e) => {
            configState[`${name}_volume`] = parseInt(e.target.value, 10);
            byId(`${name}-volume-val`).textContent = `${e.target.value}%`;
        });
    }

    // Click badge to start key capture
    document.querySelectorAll('.key-badge').forEach(btn => btn.addEventListener('click', (e) => {
        e.stopPropagation();
        activeRebindBtn?.classList.remove('rebinding');
        activeRebindBtn = btn;
        btn.classList.add('rebinding');
        btn.textContent = "PRESS...";
    }));

    function stopRebinding() {
        if (!activeRebindBtn) return;
        syncConfigUI();
        activeRebindBtn = null;
    }
    document.addEventListener('click', stopRebinding);
    document.addEventListener('keydown', (e) => {
        if (!activeRebindBtn) return;
        e.preventDefault();
        if (e.key.length === 1) {
            configState.keybinds[activeRebindBtn.getAttribute('data-action')] = e.key.toLowerCase();
        } else if (e.key === "Enter") {
            showConfigStatus("Enter cannot be assigned.", true);
        } else if (e.key !== "Escape") {
            showConfigStatus("Modifier/special keys not allowed", true);
        }
        stopRebinding();
    });

    byId('btn-config-reset').addEventListener('click', () => {
        configState = structuredClone(savedConfigState);
        syncConfigUI();
        showConfigStatus("Reverted unsaved changes");
    });

    byId('btn-config-save').addEventListener('click', async () => {
        showConfigStatus("Saving...");
        try {
            const response = await fetch('/api/users/me/config', {
                method: 'PUT',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify(configState)
            });
            if (!response.ok) throw new Error((await response.text()).trim() || "Failed to save configuration");
            configState = await response.json();
            savedConfigState = structuredClone(configState);
            syncConfigUI();
            showConfigStatus("Changes saved!");
        } catch (err) {
            console.error("Config save error:", err);
            showConfigStatus(err.message, true);
        }
    });
}

function syncConfigUI() {
    document.querySelectorAll('.key-badge').forEach(btn => {
        const key = configState.keybinds[btn.getAttribute('data-action')];
        if (key) btn.textContent = key.toUpperCase();
        btn.classList.remove('rebinding');
    });
    for (const name of ['master', 'sfx']) {
        byId(`${name}-volume`).value = configState[`${name}_volume`];
        byId(`${name}-volume-val`).textContent = `${configState[`${name}_volume`]}%`;
    }
}

function showConfigStatus(msg, isError = false) {
    const statusMsg = byId('config-status-msg');
    statusMsg.textContent = msg;
    statusMsg.style.color = isError ? "#ef4444" : "#34d399";
    setTimeout(() => {
        if (statusMsg.textContent === msg) statusMsg.textContent = "";
    }, 3000);
}
