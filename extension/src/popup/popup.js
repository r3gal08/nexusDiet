function formatDwell(sec) {
    if (!sec || sec < 1) return '0s';
    if (sec < 60) return `${sec}s`;
    const m = Math.floor(sec / 60);
    const r = sec % 60;
    return r ? `${m}m ${r}s` : `${m}m`;
}

document.addEventListener('DOMContentLoaded', () => {
    // 1. Get current tab information from content script
    chrome.tabs.query({ active: true, currentWindow: true }, (tabs) => {
        if (tabs[0]) {
            chrome.tabs.sendMessage(tabs[0].id, { type: 'GET_PAGE_DATA' }, (response) => {
                if (chrome.runtime.lastError || !response) {
                    checkLastCaptured();
                } else {
                    updateUI(response);
                }
            });
        }
    });

    // 2. Dashboard Button
    document.getElementById('open-dashboard').addEventListener('click', () => {
        const dashboardUrl = chrome.runtime.getURL('dashboard/index.html');
        chrome.tabs.create({ url: dashboardUrl });
    });

    // 3. Auto-Send Toggle and Send Data Button
    const autoSendCheckbox = document.getElementById('auto-send-checkbox');
    const sendDataBtn = document.getElementById('send-data-btn');

    chrome.storage.local.get(['autoSend'], (result) => {
        const isAutoSend = Boolean(result.autoSend);
        autoSendCheckbox.checked = isAutoSend;
    });

    autoSendCheckbox.addEventListener('change', (e) => {
        chrome.storage.local.set({ autoSend: e.target.checked });
    });

    // Handle manual send button click (allowed even when autoSend is on so users can force immediate capture)
    sendDataBtn.addEventListener('click', () => {
        chrome.tabs.query({ active: true, currentWindow: true }, (tabs) => {
            if (!tabs[0]) return;
            const originalText = sendDataBtn.textContent;
            sendDataBtn.textContent = 'Sending...';
            sendDataBtn.disabled = true;

            chrome.tabs.sendMessage(tabs[0].id, { type: 'FORCE_SEND_DATA' }, (resp) => {
                if (chrome.runtime.lastError) {
                    sendDataBtn.textContent = 'Unavailable on this tab';
                } else if (resp && resp.ok) {
                    sendDataBtn.textContent = 'Sent!';
                } else if (resp && resp.status === 401) {
                    sendDataBtn.textContent = 'Unauthorized (check API key)';
                } else {
                    sendDataBtn.textContent = 'Send failed';
                }
                setTimeout(() => {
                    sendDataBtn.textContent = originalText;
                    sendDataBtn.disabled = false;
                }, 1500);
            });
        });
    });

    // 4. Server IP & API Key management
    const ipInput = document.getElementById('server-ip');
    const apiKeyInput = document.getElementById('api-key');

    chrome.storage.local.get(['backendIP', 'apiKey'], (result) => {
        ipInput.value = result.backendIP || 'localhost';
        apiKeyInput.value = result.apiKey || '';
    });

    ipInput.addEventListener('input', (e) => {
        chrome.storage.local.set({ backendIP: e.target.value.trim() });
    });

    apiKeyInput.addEventListener('input', (e) => {
        chrome.storage.local.set({ apiKey: e.target.value.trim() });
    });
});

function checkLastCaptured() {
    chrome.storage.local.get(['lastPageData'], (result) => {
        if (result.lastPageData) {
            updateUI(result.lastPageData);
        } else {
            document.getElementById('page-title').textContent = 'No scannable page active';
        }
    });
}

function updateUI(data) {
    if (data && data.title) {
        document.getElementById('page-title').textContent = data.title;
    }
    const metaEl = document.getElementById('page-meta');
    if (metaEl && data) {
        const pills = [];
        if (data.platform) pills.push(data.platform);
        if (data.source && data.source !== data.platform) pills.push(data.source);
        if (typeof data.dwellSeconds === 'number') pills.push(`⏱ ${formatDwell(data.dwellSeconds)}`);
        if (typeof data.scrollDepth === 'number' && data.scrollDepth > 0) pills.push(`↕ ${data.scrollDepth}%`);

        if (pills.length) {
            metaEl.style.display = 'flex';
            metaEl.innerHTML = '';
            pills.forEach((txt) => {
                const span = document.createElement('span');
                span.className = 'meta-pill';
                span.textContent = txt;
                metaEl.appendChild(span);
            });
        }
    }
}
