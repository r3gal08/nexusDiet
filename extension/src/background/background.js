// Background service worker — handles single /ingest, batched /ingest-batch,
// and browser-cached image attachment for sparse-text memes/screenshots/infographics.

const MAX_VISION_IMAGE_BYTES = 2.5 * 1024 * 1024; // 2.5 MiB

chrome.runtime.onInstalled.addListener(() => {
    console.log('Nexus Diet GPU extension installed.');
});

function buildBaseUrl(rawHost) {
    let targetHost = (rawHost || 'localhost').trim().replace(/\/+$/, '');
    if (targetHost.startsWith('http://') || targetHost.startsWith('https://')) {
        return targetHost;
    }
    if (targetHost === 'localhost' || targetHost === '127.0.0.1') {
        return `http://${targetHost}:3000`;
    }
    if (targetHost.startsWith('localhost:') || targetHost.startsWith('127.0.0.1:')) {
        return `http://${targetHost}`;
    }
    return `https://${targetHost}`;
}

function arrayBufferToBase64(buffer) {
    const bytes = new Uint8Array(buffer);
    const chunkSize = 0x8000;
    let binary = '';
    for (let i = 0; i < bytes.length; i += chunkSize) {
        binary += String.fromCharCode(...bytes.subarray(i, i + chunkSize));
    }
    return btoa(binary);
}

/**
 * When a Reddit/Facebook/X post is mostly an image (meme, screenshot, chart) with <35 words of text
 * and >=4s dwell, pull the image from browser cache as base64 so Ollama's vision model can read it.
 */
async function enrichWithVisionImage(item) {
    const out = {
        visitKey: item.visitKey || '',
        url: item.url,
        title: item.title || '',
        text: item.text || '',
        discussionText: item.discussionText || '',
        snippet: item.snippet || '',
        siteName: item.siteName || '',
        byline: item.byline || '',
        publishedTime: item.publishedTime || '',
        wordCount: item.wordCount || 0,
        imageBase64: '',
        imageUrl: item.imageUrl || '',
        platform: item.platform || 'Web',
        medium: item.medium || 'article',
        depth: item.depth || 'deep',
        source: item.source || '',
        dwellSeconds: item.dwellSeconds || 0,
        scrollDepth: item.scrollDepth || 0,
        reanalyze: Boolean(item.reanalyze),
    };

    if (out.imageUrl && out.wordCount < 35 && out.dwellSeconds >= 4) {
        try {
            const resp = await fetch(out.imageUrl, { cache: 'force-cache' }).catch(() =>
                fetch(out.imageUrl)
            );
            if (resp && resp.ok) {
                const buf = await resp.arrayBuffer();
                if (buf.byteLength > 0 && buf.byteLength <= MAX_VISION_IMAGE_BYTES) {
                    out.imageBase64 = arrayBufferToBase64(buf);
                }
            }
        } catch {
            // Leave imageUrl in place as server-side fallback
        }
    }

    return out;
}

chrome.runtime.onMessage.addListener((request, sender, sendResponse) => {
    if (request.type !== 'DATA_COLLECTED' && request.type !== 'BATCH_COLLECTED') {
        return false;
    }

    chrome.storage.local.get(['backendIP', 'apiKey'], async (result) => {
        const baseUrl = buildBaseUrl(result.backendIP);
        const headers = { 'Content-Type': 'application/json' };
        if (result.apiKey && result.apiKey.trim()) {
            headers['Authorization'] = `Bearer ${result.apiKey.trim()}`;
        }

        try {
            if (request.type === 'DATA_COLLECTED') {
                const d = request.data || {};
                if (!d.url || (!d.text && !d.title && !d.imageUrl)) {
                    sendResponse({ ok: false, error: 'Missing URL or content' });
                    return;
                }
                const enriched = await enrichWithVisionImage(d);
                const res = await fetch(`${baseUrl}/ingest`, {
                    method: 'POST',
                    headers,
                    body: JSON.stringify(enriched),
                });
                if (!res.ok) {
                    const errText = await res.text().catch(() => '');
                    sendResponse({ ok: false, status: res.status, error: errText || `HTTP ${res.status}` });
                    return;
                }
                chrome.storage.local.set({ lastPageData: d });
                sendResponse({ ok: true, status: res.status });
                return;
            }

            // BATCH_COLLECTED
            const rawItems = Array.isArray(request.items) ? request.items : [];
            if (rawItems.length === 0) {
                sendResponse({ ok: true, status: 200 });
                return;
            }
            const enrichedItems = await Promise.all(rawItems.map(enrichWithVisionImage));
            const res = await fetch(`${baseUrl}/ingest-batch`, {
                method: 'POST',
                headers,
                body: JSON.stringify({ items: enrichedItems }),
            });
            if (!res.ok) {
                const errText = await res.text().catch(() => '');
                sendResponse({ ok: false, status: res.status, error: errText || `HTTP ${res.status}` });
                return;
            }
            chrome.storage.local.set({ lastPageData: rawItems[rawItems.length - 1] });
            sendResponse({ ok: true, status: res.status });
        } catch (err) {
            console.error('Fetch failed:', err.name, err.message);
            sendResponse({ ok: false, error: err.message });
        }
    });

    return true;
});
