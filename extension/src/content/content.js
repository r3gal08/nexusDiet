// Content script orchestrator (GPU-First):
// - Single pages (articles, Reddit threads w/ separate comment tone, YouTube videos w/ ad guard, FB permalinks)
// - Per-card Feed tracking (<3s ignored, 3-9s individual "skim" cards via /ingest-batch, >=10s "deep" cards)
// - Per-Short YouTube Shorts tracking (<3s ignored, 3-9s "skim", >=10s "deep")
import {
    shouldSkipAutoSend,
    getNormalizedPathKey,
    detectPageContext,
    isYouTubeAdPlaying,
    extractSinglePageData,
} from './extractors';
import { FeedSessionTracker, MIN_SKIM_DWELL_SEC, DEEP_DWELL_SEC } from './feedTracker';

const IDLE_TIMEOUT_MS = 60_000;
const MIN_SINGLE_DWELL_SEC = 5;
const HEARTBEAT_DELTA_SEC = 30;

function makeKey() {
    if (typeof crypto !== 'undefined' && crypto.randomUUID) {
        return crypto.randomUUID();
    }
    return `${Date.now()}-${Math.random().toString(36).slice(2, 11)}`;
}

let currentUrl = window.location.href;
let pageContext = detectPageContext(window.location);
let visitKey = makeKey();
let activeDwellSeconds = 0;
let lastReportedDwell = 0;
let lastExtractedScroll = 0;
let lastHadDiscussion = false;
let maxScrollDepth = 0;
let hasSentInitial = false;
let lastActivityAt = Date.now();
let cachedExtraction = null;
let feedTracker = null;

// Rolling YouTube Shorts session
let shortsSessionKey = makeKey();
const shortsItems = new Map();

function sendSingleToBackground(payload, force = false) {
    return new Promise((resolve) => {
        chrome.storage.local.get(['autoSend'], (result) => {
            if (!force && !result.autoSend) {
                resolve({ skipped: true, reason: 'autoSend disabled' });
                return;
            }
            if (!force && shouldSkipAutoSend(payload.url)) {
                resolve({ skipped: true, reason: 'filtered utility URL' });
                return;
            }
            if (!payload.text && !payload.title && !payload.imageUrl) {
                resolve({ skipped: true, reason: 'empty payload' });
                return;
            }

            try {
                chrome.runtime.sendMessage({ type: 'DATA_COLLECTED', data: payload }, (resp) => {
                    if (chrome.runtime.lastError) {
                        resolve({ ok: false, error: chrome.runtime.lastError.message });
                    } else {
                        resolve(resp || { ok: true });
                    }
                });
            } catch (err) {
                resolve({ ok: false, error: String(err) });
            }
        });
    });
}

function sendBatchToBackground(items, force = false) {
    return new Promise((resolve) => {
        chrome.storage.local.get(['autoSend'], (result) => {
            if (!force && !result.autoSend) {
                resolve({ skipped: true, reason: 'autoSend disabled' });
                return;
            }
            const filtered = force ? items : items.filter((it) => !shouldSkipAutoSend(it.url));
            if (filtered.length === 0) {
                resolve({ skipped: true, reason: 'empty batch' });
                return;
            }

            try {
                chrome.runtime.sendMessage({ type: 'BATCH_COLLECTED', items: filtered }, (resp) => {
                    if (chrome.runtime.lastError) {
                        resolve({ ok: false, error: chrome.runtime.lastError.message });
                    } else {
                        resolve(resp || { ok: true });
                    }
                });
            } catch (err) {
                resolve({ ok: false, error: String(err) });
            }
        });
    });
}

function initModeForCurrentRoute() {
    feedTracker?.stop();
    feedTracker = null;

    pageContext = detectPageContext(window.location);
    visitKey = makeKey();
    activeDwellSeconds = 0;
    lastReportedDwell = 0;
    lastExtractedScroll = 0;
    lastHadDiscussion = false;
    maxScrollDepth = 0;
    hasSentInitial = false;
    cachedExtraction = null;
    lastActivityAt = Date.now();

    if (pageContext.mode === 'feed') {
        feedTracker = new FeedSessionTracker({
            sessionKey: visitKey,
            pageUrl: currentUrl,
            pageContext,
            sendSingle: sendSingleToBackground,
            sendBatch: sendBatchToBackground,
        });
        feedTracker.start();
    }
}

function markActivity() {
    lastActivityAt = Date.now();
}

function updateScrollDepth() {
    markActivity();
    const docEl = document.documentElement;
    const body = document.body;
    const scrollHeight = Math.max(docEl ? docEl.scrollHeight : 0, body ? body.scrollHeight : 0);
    const viewportHeight = window.innerHeight || 0;
    const scrollTop = window.scrollY || (docEl ? docEl.scrollTop : 0) || 0;

    if (scrollHeight <= viewportHeight) {
        maxScrollDepth = Math.max(maxScrollDepth, 100);
        return;
    }
    const pct = Math.min(100, Math.round(((scrollTop + viewportHeight) / scrollHeight) * 100));
    if (pct > maxScrollDepth) {
        maxScrollDepth = pct;
    }
}

function isMediaPlaying() {
    const mediaEls = document.querySelectorAll('video, audio');
    for (const el of mediaEls) {
        if (!el.paused && !el.ended && el.readyState > 2) {
            return true;
        }
    }
    return false;
}

function buildSinglePayload(urlOverride, refreshDom = false) {
    const scrolledDeeper = (maxScrollDepth - lastExtractedScroll) >= 15;
    if (!cachedExtraction || refreshDom || scrolledDeeper) {
        cachedExtraction = extractSinglePageData(pageContext);
        lastExtractedScroll = maxScrollDepth;
    }
    const ex = cachedExtraction;
    const wordCount = ex.text ? ex.text.split(/\s+/).filter(Boolean).length : 0;
    const newlyLoadedDiscussion = Boolean(ex.discussionText) && !lastHadDiscussion && hasSentInitial;
    if (ex.discussionText) {
        lastHadDiscussion = true;
    }

    return {
        visitKey,
        url: urlOverride || currentUrl,
        title: ex.title,
        text: ex.text,
        discussionText: ex.discussionText || '',
        imageUrl: ex.imageUrl || '',
        snippet: ex.snippet,
        siteName: ex.siteName,
        byline: ex.byline,
        publishedTime: ex.publishedTime,
        wordCount,
        platform: ex.platform,
        medium: ex.medium,
        depth: activeDwellSeconds >= DEEP_DWELL_SEC ? 'deep' : 'skim',
        source: ex.source,
        dwellSeconds: activeDwellSeconds,
        scrollDepth: maxScrollDepth,
        // Re-run GPU analysis once if user scrolled into comments after initial capture so discussion_tone gets scored!
        reanalyze: newlyLoadedDiscussion,
        timestamp: new Date().toISOString(),
    };
}

function dispatchSingleVisit({ force = false, urlOverride = null, refreshDom = false } = {}) {
    if (pageContext.mode === 'ignore' && !force) {
        return Promise.resolve({ skipped: true, reason: 'ignored route' });
    }
    if (!force && activeDwellSeconds < MIN_SINGLE_DWELL_SEC) {
        return Promise.resolve({ skipped: true, reason: 'below dwell threshold' });
    }
    const bodyLen = document.body?.innerText?.trim().length || 0;
    if (!force && !hasSentInitial && bodyLen < 60 && pageContext.platform === 'Web') {
        return Promise.resolve({ skipped: true, reason: 'insufficient text' });
    }
    if (!force && hasSentInitial && activeDwellSeconds <= lastReportedDwell) {
        return Promise.resolve({ skipped: true, reason: 'no new dwell time' });
    }

    const payload = buildSinglePayload(urlOverride, refreshDom || !hasSentInitial);
    hasSentInitial = true;
    lastReportedDwell = activeDwellSeconds;
    return sendSingleToBackground(payload, force);
}

/* ── Per-Short YouTube Shorts Tracking ──────────────────────────── */
function toShortPayload(item) {
    const text = `[${item.source}] ${item.title}`;
    return {
        visitKey: `${shortsSessionKey}:short:${encodeURIComponent(item.key)}`,
        url: item.url,
        title: item.title,
        text,
        discussionText: '',
        imageUrl: '',
        snippet: item.title,
        siteName: 'YouTube',
        byline: item.source,
        publishedTime: '',
        wordCount: text.split(/\s+/).filter(Boolean).length,
        platform: 'YouTube',
        medium: 'video',
        depth: item.dwell >= DEEP_DWELL_SEC ? 'deep' : 'skim',
        source: item.source,
        dwellSeconds: item.dwell,
        scrollDepth: 100,
        reanalyze: false,
        timestamp: new Date().toISOString(),
    };
}

function tickShorts() {
    const key = getNormalizedPathKey(currentUrl);
    let item = shortsItems.get(key);
    if (!item || item.dwell === 2) {
        const ex = extractSinglePageData(pageContext);
        item = shortsItems.get(key) || {
            key,
            url: currentUrl,
            title: ex.title,
            source: ex.source,
            dwell: 0,
            lastSentDwell: 0,
        };
        item.title = ex.title || item.title;
        item.source = ex.source || item.source;
        shortsItems.set(key, item);
    }

    item.dwell += 1;

    if (item.dwell === DEEP_DWELL_SEC) {
        item.lastSentDwell = item.dwell;
        sendSingleToBackground(toShortPayload(item), false);
    } else if (item.dwell > DEEP_DWELL_SEC && (item.dwell - item.lastSentDwell) >= HEARTBEAT_DELTA_SEC) {
        item.lastSentDwell = item.dwell;
        sendSingleToBackground(toShortPayload(item), false);
    }
}

function flushShortsSession(force = false) {
    const batch = [];
    for (const item of shortsItems.values()) {
        if (item.dwell >= MIN_SKIM_DWELL_SEC && item.dwell > item.lastSentDwell) {
            batch.push(toShortPayload(item));
            item.lastSentDwell = item.dwell;
        }
    }
    if (batch.length === 0) return Promise.resolve({ skipped: true });
    return sendBatchToBackground(batch, force);
}

function flushCurrentState({ force = false } = {}) {
    if (pageContext.mode === 'feed' && feedTracker) {
        return feedTracker.flushAll({ maxScrollDepth, force });
    }
    if (pageContext.mode === 'shorts') {
        return flushShortsSession(force);
    }
    if (pageContext.mode === 'single') {
        return dispatchSingleVisit({ force, urlOverride: currentUrl, refreshDom: false });
    }
    return Promise.resolve({ skipped: true });
}

function handleRouteChange(nextUrl) {
    if (getNormalizedPathKey(nextUrl) === getNormalizedPathKey(currentUrl)) {
        return;
    }

    const wasShorts = pageContext.mode === 'shorts';
    const nextCtx = detectPageContext(new URL(nextUrl, window.location.origin));

    if (wasShorts && nextCtx.mode === 'shorts') {
        currentUrl = nextUrl;
        pageContext = nextCtx;
        activeDwellSeconds = 0;
        lastActivityAt = Date.now();
        return;
    }

    flushCurrentState({ force: false });

    if (wasShorts && nextCtx.mode !== 'shorts') {
        shortsItems.clear();
        shortsSessionKey = makeKey();
    }

    currentUrl = nextUrl;
    initModeForCurrentRoute();
}

initModeForCurrentRoute();

['mousemove', 'keydown', 'click', 'touchstart', 'wheel'].forEach((evt) => {
    window.addEventListener(evt, markActivity, { passive: true });
});
window.addEventListener('scroll', updateScrollDepth, { passive: true });

setInterval(() => {
    if (window.location.href !== currentUrl) {
        handleRouteChange(window.location.href);
    }

    const isVisible = document.visibilityState === 'visible';
    const isRecentlyActive = (Date.now() - lastActivityAt) < IDLE_TIMEOUT_MS;
    if (!isVisible || (!isRecentlyActive && !isMediaPlaying())) {
        return;
    }

    if (pageContext.platform === 'YouTube' && isYouTubeAdPlaying()) {
        return;
    }

    activeDwellSeconds += 1;

    if (pageContext.mode === 'feed' && feedTracker) {
        feedTracker.pageContext = detectPageContext(window.location);
        feedTracker.tick(maxScrollDepth);
    } else if (pageContext.mode === 'shorts') {
        tickShorts();
    } else if (pageContext.mode === 'single') {
        if (!hasSentInitial && activeDwellSeconds === MIN_SINGLE_DWELL_SEC) {
            dispatchSingleVisit({ refreshDom: true });
        } else if (hasSentInitial && (activeDwellSeconds - lastReportedDwell) >= HEARTBEAT_DELTA_SEC) {
            dispatchSingleVisit({ refreshDom: false });
        }
    }
}, 1000);

window.addEventListener('popstate', () => handleRouteChange(window.location.href));
window.addEventListener('hashchange', () => handleRouteChange(window.location.href));
window.addEventListener('yt-navigate-finish', () => handleRouteChange(window.location.href));

document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'hidden') {
        flushCurrentState({ force: false });
    } else {
        markActivity();
    }
});

window.addEventListener('pagehide', () => {
    flushCurrentState({ force: false });
});

chrome.runtime.onMessage.addListener((request, sender, sendResponse) => {
    if (request.type === 'GET_PAGE_DATA') {
        if (pageContext.mode === 'feed' && feedTracker) {
            feedTracker.pageContext = detectPageContext(window.location);
            sendResponse({
                ...feedTracker.getPopupSummary(),
                scrollDepth: maxScrollDepth,
            });
            return false;
        }
        const ex = extractSinglePageData(detectPageContext(window.location));
        sendResponse({
            title: ex.title || document.title,
            url: window.location.href,
            platform: ex.platform,
            source: ex.source,
            dwellSeconds: activeDwellSeconds,
            scrollDepth: maxScrollDepth,
        });
        return false;
    }

    if (request.type === 'FORCE_SEND_DATA') {
        updateScrollDepth();
        if (pageContext.mode === 'shorts') {
            const ex = extractSinglePageData(pageContext);
            const item = {
                key: getNormalizedPathKey(currentUrl),
                url: currentUrl,
                title: ex.title,
                source: ex.source,
                dwell: Math.max(1, activeDwellSeconds),
                lastSentDwell: 0,
            };
            sendSingleToBackground(toShortPayload(item), true).then(sendResponse);
            return true;
        }
        flushCurrentState({ force: true }).then(sendResponse);
        return true;
    }

    return false;
});
