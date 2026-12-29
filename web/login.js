document.addEventListener('DOMContentLoaded', async () => {
    // Every visit starts on this page, so the offline page is saved here.
    navigator.serviceWorker?.register('/sw.js')
        .catch((err) => console.error('Saving the offline page failed:', err));

    // Wipe the previous player's cache as soon as the login page opens
    localStorage.removeItem('user_stats');
    localStorage.removeItem('user_achievements');

    const errorLabel = document.getElementById('error-label');
    const btnGuest = document.getElementById('btn-guest');
    const errorMsg = new URLSearchParams(window.location.search).get('error');
    if (errorMsg) errorLabel.textContent = errorMsg;

    document.getElementById('btn-login').addEventListener('click', () => {
        window.location.href = '/api/auth/login';
    });

    btnGuest.addEventListener('click', async () => {
        btnGuest.disabled = true;
        try {
            const res = await fetch('/api/auth/guest', { method: 'POST' });
            if (!res.ok) throw new Error(await res.text());
            window.location.href = (await res.json()).redirect;
        } catch (err) {
            console.error('Guest login failed:', err);
            errorLabel.textContent = 'Could not start a guest game. Please try again.';
            btnGuest.disabled = false;
        }
    });

    // Already logged in: skip this page. The lobby sends players without a name
    // to the name page.
    if (!errorMsg) {
        try {
            const res = await fetch('/api/auth/me');
            if (res.ok) window.location.href = '/lobby.html';
        } catch (err) {
            console.error('Login check failed:', err);
        }
    }
});
