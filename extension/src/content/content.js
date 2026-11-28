// Content script — tracks active dwell time, scroll depth, SPA navigations,
// and extracts readable text locally via Readability.js + platform-aware adapters.
// Only clean text & engagement metadata ever leave the browser.
import { Readability } from '@mozilla/readability';

const IDLE_TIMEOUT_MS = 60_000;      // Stop counting dwell after 60s of inactivity (unless video is playing)
const MIN_AUTO_DWELL_SEC = 5;        // Ignore <5s accidental clicks / instant redirects when autoSend is on
const HEARTBEAT_DELTA_SEC = 30;      // Send dwell update every 30s of new active viewing

function makeVisitKey() {
    if (typeof crypto !== 'undefined' && crypto.randomUUID) {
        return crypto.randomUUID();
    }
    return `${Date.now()}-${Math.random().toString(36).slice(2, 11)}`;
}

// Per-page-view tracking state (reset on SPA URL changes)
let currentUrl = window.location.href;
let visitKey = makeVisitKey();
let activeDwellSeconds = 0;
let lastReportedDwell = 0;
let maxScrollDepth = 0;
let hasSentInitial = false;
let lastActivityAt = Date.now();
let cachedExtraction = null;

function markActivity() {
    lastActivityAt = Date.now();
}

function updateScrollDepth() {
    markActivity();
    const docEl = document.documentElement;
    const body = document.body;
    const scrollHeight = Math.max(
        docEl ? docEl.scrollHeight : 0,
        body ? body.scrollHeight : 0
    );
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
    const videos = document.querySelectorAll('video, audio');
    for (const el of videos) {
        if (!el.paused && !el.ended && el.readyState > 2) {
            return true;
        }
    }
    return false;
}

function getNormalizedPathKey(urlStr) {
    try {
        const u = new URL(urlStr);
        // On YouTube, video ID is in search (?v=); ignore transient timestamps (&t=)
        if (u.hostname.includes('youtube.com')) {
            const v = u.searchParams.get('v');
            return `${u.origin}${u.pathname}${v ? `?v=${v}` : ''}`;
        }
        return `${u.origin}${u.pathname}${u.search}`;
    } catch {
        return urlStr;
    }
}

// Platform-aware extraction adapters (YouTube, Reddit, X, Instagram, Forums, General Web)
function extractPlatformData() {
    const host = window.location.hostname.replace(/^www\./, '').toLowerCase();
    const path = window.location.pathname;

    // 1. YouTube
    if (host === 'youtube.com' || host === 'm.youtube.com') {
        const titleEl =
            document.querySelector('h1.ytd-watch-metadata yt-formatted-string') ||
            document.querySelector('h1.ytd-video-primary-info-renderer') ||
            document.querySelector('meta[name="title"]');
        const channelEl =
            document.querySelector('#channel-name yt-formatted-string a') ||
            document.querySelector('ytd-channel-name a') ||
            document.querySelector('link[itemprop="name"]');
        const descEl =
            document.querySelector('#description-inline-expander') ||
            document.querySelector('meta[name="description"]');

        const title = (
            titleEl?.textContent ||
            titleEl?.getAttribute?.('content') ||
            document.title.replace(/\s*-\s*YouTube$/, '')
        ).trim();
        const source = (
            channelEl?.textContent ||
            channelEl?.getAttribute?.('content') ||
            'YouTube'
        ).trim();
        const desc = (
            descEl?.textContent ||
            descEl?.getAttribute?.('content') ||
            ''
        ).trim();
        const text = [title, desc].filter(Boolean).join('\n\n').slice(0, 6000);

        return {
            platform: 'YouTube',
            medium: 'video',
            source,
            title,
            text,
            snippet: desc.slice(0, 500) || title,
            siteName: 'YouTube',
            byline: source,
            publishedTime: document.querySelector('meta[itemprop="datePublished"]')?.getAttribute('content') || '',
        };
    }

    // 2. Reddit
    if (host === 'reddit.com' || host === 'old.reddit.com' || host.endsWith('.reddit.com')) {
        const subMatch = path.match(/^\/r\/([^/]+)/i);
        const source = subMatch ? `r/${subMatch[1]}` : 'Reddit';
        const titleEl =
            document.querySelector('shreddit-title') ||
            document.querySelector('h1[slot="title"]') ||
            document.querySelector('h1');
        const title = (
            titleEl?.getAttribute?.('title') ||
            titleEl?.textContent ||
            document.title
        ).trim();

        const postBody =
            document.querySelector('[slot="text-body"]')?.innerText ||
            document.querySelector('div[data-test-id="post-content"]')?.innerText ||
            document.querySelector('.expando .usertext-body')?.innerText ||
            '';
        const fallbackBody = (document.body?.innerText || '').slice(0, 4000);
        const text = [title, postBody || fallbackBody].filter(Boolean).join('\n\n').slice(0, 8000);

        return {
            platform: 'Reddit',
            medium: 'forum',
            source,
            title,
            text,
            snippet: (postBody || title).replace(/\s+/g, ' ').trim().slice(0, 500),
            siteName: 'Reddit',
            byline: '',
            publishedTime: document.querySelector('time')?.getAttribute('datetime') || '',
        };
    }

    // 3. X / Twitter
    if (host === 'x.com' || host === 'twitter.com' || host === 'mobile.twitter.com') {
        const handleMatch = path.match(/^\/([A-Za-z0-9_]{1,15})(?:\/|$)/);
        const reserved = new Set(['home', 'explore', 'notifications', 'messages', 'search', 'i', 'settings']);
        const source = handleMatch && !reserved.has(handleMatch[1].toLowerCase()) ? `@${handleMatch[1]}` : 'X Feed';
        const tweets = Array.from(document.querySelectorAll('article [data-testid="tweetText"]'))
            .slice(0, 8)
            .map((el) => el.innerText.trim())
            .filter(Boolean);
        const text = tweets.join('\n\n') || (document.body?.innerText || '').slice(0, 3000);
        const title = tweets[0]?.slice(0, 120) || document.title;

        return {
            platform: 'X',
            medium: 'feed',
            source,
            title,
            text,
            snippet: text.replace(/\s+/g, ' ').slice(0, 500),
            siteName: 'X',
            byline: source,
            publishedTime: document.querySelector('article time')?.getAttribute('datetime') || '',
        };
    }

    // 4. Instagram
    if (host === 'instagram.com') {
        const text = (document.querySelector('main')?.innerText || document.body?.innerText || '').slice(0, 3000);
        return {
            platform: 'Instagram',
            medium: 'feed',
            source: 'Instagram',
            title: document.title,
            text,
            snippet: text.replace(/\s+/g, ' ').slice(0, 500),
            siteName: 'Instagram',
            byline: '',
            publishedTime: document.querySelector('time')?.getAttribute('datetime') || '',
        };
    }

    // 5. General Web (with Readability.js)
    const docClone = document.cloneNode(true);
    let article = null;
    try {
        article = new Readability(docClone).parse();
    } catch {
        article = null;
    }

    const text = (article?.textContent || document.body?.innerText || '').trim();
    const title = (article?.title || document.title || '').trim();
    const snippet = (article?.excerpt || text.substring(0, 500)).replace(/\s+/g, ' ').trim();
    const siteName = (article?.siteName || '').trim();
    const byline = (article?.byline || '').trim();
    const publishedTime = (
        article?.publishedTime ||
        document.querySelector('meta[property="article:published_time"]')?.getAttribute('content') ||
        document.querySelector('time[datetime]')?.getAttribute('datetime') ||
        ''
    ).trim();

    let medium = 'article';
    let source = siteName || host;
    if (host === 'news.ycombinator.com') {
        medium = 'forum';
        source = 'Hacker News';
    } else if (host === 'lobste.rs') {
        medium = 'forum';
        source = 'Lobsters';
    }

    return {
        platform: 'Web',
        medium,
        source,
        title,
        text,
        snippet,
        siteName,
        byline,
        publishedTime,
    };
}

function buildPayload(urlOverride, useCached = false) {
    if (!useCached || !cachedExtraction) {
        cachedExtraction = extractPlatformData();
    }
    const ex = cachedExtraction;
    const wordCount = ex.text ? ex.text.split(/\s+/).filter(Boolean).length : 0;

    return {
        visitKey,
        url: urlOverride || currentUrl,
        title: ex.title,
        text: ex.text,
        snippet: ex.snippet,
        siteName: ex.siteName,
        byline: ex.byline,
        publishedTime: ex.publishedTime,
        wordCount,
        platform: ex.platform,
        medium: ex.medium,
        source: ex.source,
        dwellSeconds: activeDwellSeconds,
        scrollDepth: maxScrollDepth,
        timestamp: new Date().toISOString(),
    };
}

function dispatchVisit({ force = false, urlOverride = null, useCached = false } = {}) {
    return new Promise((resolve) => {
        chrome.storage.local.get(['autoSend'], (result) => {
            const isAutoSend = Boolean(result.autoSend);
            if (!force && !isAutoSend) {
                resolve({ skipped: true, reason: 'autoSend disabled' });
                return;
            }

            if (!force && activeDwellSeconds < MIN_AUTO_DWELL_SEC) {
                resolve({ skipped: true, reason: 'below dwell threshold' });
                return;
            }

            // Avoid sending blank/utility pages
            const bodyLen = document.body?.innerText?.trim().length || 0;
            if (!force && !hasSentInitial && bodyLen < 80) {
                resolve({ skipped: true, reason: 'insufficient text' });
                return;
            }

            // If we already sent the initial payload, only send updates when dwell increased
            if (!force && hasSentInitial && activeDwellSeconds <= lastReportedDwell) {
                resolve({ skipped: true, reason: 'no new dwell time' });
                return;
            }

            const payload = buildPayload(urlOverride, useCached || hasSentInitial);
            if (!payload.text && !payload.title) {
                resolve({ skipped: true, reason: 'empty payload' });
                return;
            }

            hasSentInitial = true;
            lastReportedDwell = activeDwellSeconds;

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

function handleRouteChange(nextUrl) {
    if (getNormalizedPathKey(nextUrl) === getNormalizedPathKey(currentUrl)) {
        return;
    }

    // Flush final dwell metrics for the page the user is leaving
    if (hasSentInitial || activeDwellSeconds >= MIN_AUTO_DWELL_SEC) {
        dispatchVisit({ urlOverride: currentUrl, useCached: true });
    }

    // Reset session state for the new SPA route
    currentUrl = nextUrl;
    visitKey = makeVisitKey();
    activeDwellSeconds = 0;
    lastReportedDwell = 0;
    maxScrollDepth = 0;
    hasSentInitial = false;
    cachedExtraction = null;
    lastActivityAt = Date.now();
}

// User interaction & scroll listeners
['mousemove', 'keydown', 'click', 'touchstart', 'wheel'].forEach((evt) => {
    window.addEventListener(evt, markActivity, { passive: true });
});
window.addEventListener('scroll', updateScrollDepth, { passive: true });

// Active dwell ticker (1 Hz) + SPA navigation detection
setInterval(() => {
    if (window.location.href !== currentUrl) {
        handleRouteChange(window.location.href);
    }

    const isVisible = document.visibilityState === 'visible';
    const isRecentlyActive = (Date.now() - lastActivityAt) < IDLE_TIMEOUT_MS;

    if (isVisible && (isRecentlyActive || isMediaPlaying())) {
        activeDwellSeconds += 1;

        if (!hasSentInitial && activeDwellSeconds === MIN_AUTO_DWELL_SEC) {
            dispatchVisit();
        } else if (hasSentInitial && (activeDwellSeconds - lastReportedDwell) >= HEARTBEAT_DELTA_SEC) {
            dispatchVisit({ useCached: true });
        }
    }
}, 1000);

// SPA events
window.addEventListener('popstate', () => handleRouteChange(window.location.href));
window.addEventListener('hashchange', () => handleRouteChange(window.location.href));
window.addEventListener('yt-navigate-finish', () => handleRouteChange(window.location.href));

// Flush when tab is hidden or closed
document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'hidden') {
        dispatchVisit({ useCached: hasSentInitial });
    } else {
        markActivity();
    }
});

window.addEventListener('pagehide', () => {
    dispatchVisit({ useCached: hasSentInitial });
});

// Listen for requests from popup context
chrome.runtime.onMessage.addListener((request, sender, sendResponse) => {
    if (request.type === 'GET_PAGE_DATA') {
        const ex = extractPlatformData();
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
        dispatchVisit({ force: true, useCached: false }).then((result) => {
            sendResponse(result);
        });
        return true; // keep channel open for async response
    }

    return false;
});
