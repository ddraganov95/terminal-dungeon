document.addEventListener('DOMContentLoaded', () => {
    const submitBtn = document.getElementById('submit-btn');
    const usernameInput = document.getElementById('username');
    const errorLabel = document.getElementById('error-label');

    async function submitName() {
        errorLabel.textContent = '';
        submitBtn.disabled = true;
        try {
            const res = await fetch('/api/users', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ player_id: usernameInput.value.trim() })
            });
            if (res.status === 401) {
                window.location.href = '/';
                return;
            }
            if (!res.ok) {
                errorLabel.textContent = await res.text();
                return;
            }
            window.location.href = (await res.json()).redirect;
        } catch (err) {
            console.error('Saving the name failed:', err);
            errorLabel.textContent = 'Could not reach the server. Please try again.';
        } finally {
            submitBtn.disabled = false;
        }
    }

    submitBtn.addEventListener('click', submitName);
    usernameInput.addEventListener('keydown', (e) => {
        if (e.key === 'Enter' && !submitBtn.disabled) submitName();
    });
});
