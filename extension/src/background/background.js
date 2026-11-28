// Background service worker

chrome.runtime.onInstalled.addListener(() => {
    console.log('Nexus Diet extension installed.');
});

function buildIngestEndpoint(rawHost) {
    let targetHost = (rawHost || 'localhost').trim().replace(/\/+$/, '');
    if (targetHost.startsWith('http://') || targetHost.startsWith('https://')) {
        return `${targetHost}/ingest`;
    }
    if (targetHost === 'localhost' || targetHost === '127.0.0.1') {
        return `http://${targetHost}:3000/ingest`;
    }
    if (targetHost.startsWith('localhost:') || targetHost.startsWith('127.0.0.1:')) {
        return `http://${targetHost}/ingest`;
    }
    // Default remote hosts to Caddy HTTPS
    return `https://${targetHost}/ingest`;
}

// Listener for messages from content scripts or popup
chrome.runtime.onMessage.addListener((request, sender, sendResponse) => {
    if (request.type !== 'DATA_COLLECTED') {
        return false;
    }

    const d = request.data || {};
    if (!d.url || (!d.text && !d.title)) {
        sendResponse({ ok: false, error: 'Missing URL or content' });
        return false;
    }

    chrome.storage.local.get(['backendIP', 'apiKey'], (result) => {
        const endpoint = buildIngestEndpoint(result.backendIP);
        const headers = { 'Content-Type': 'application/json' };
        if (result.apiKey && result.apiKey.trim()) {
            headers['Authorization'] = `Bearer ${result.apiKey.trim()}`;
        }

        fetch(endpoint, {
            method: 'POST',
            headers,
            body: JSON.stringify({
                visitKey: d.visitKey || '',
                url: d.url,
                title: d.title || '',
                text: d.text || '',
                snippet: d.snippet || '',
                siteName: d.siteName || '',
                byline: d.byline || '',
                publishedTime: d.publishedTime || '',
                wordCount: d.wordCount || 0,
                platform: d.platform || 'Web',
                medium: d.medium || 'article',
                source: d.source || '',
                dwellSeconds: d.dwellSeconds || 0,
                scrollDepth: d.scrollDepth || 0,
            }),
        })
            .then(async (res) => {
                if (!res.ok) {
                    const errText = await res.text().catch(() => '');
                    console.error(`Ingest rejected (${res.status}):`, errText);
                    sendResponse({ ok: false, status: res.status, error: errText || `HTTP ${res.status}` });
                    return;
                }
                chrome.storage.local.set({ lastPageData: d });
                sendResponse({ ok: true, status: res.status });
            })
            .catch((err) => {
                console.error('Fetch failed:', err.name, err.message, 'Endpoint:', endpoint);
                sendResponse({ ok: false, error: err.message });
            });
    });

    // Keep message channel open for async fetch response
    return true;
});
