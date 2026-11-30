// GPU-First Per-Card Viewport Feed Tracker:
// - < 3s in reading zone: ignored completely (fly-by scroll)
// - 3s to 9s in reading zone: classified & stored as its own individual "skim" card via /ingest-batch
// - >= 10s in reading zone: promoted immediately to a "deep" visit (and updated on further reading/video playback)
import { queryFeedCardElements, extractFeedCard } from './extractors';

export const MIN_SKIM_DWELL_SEC = 3;
export const DEEP_DWELL_SEC = 10;
const DEEP_HEARTBEAT_DELTA_SEC = 25;
const BATCH_FLUSH_INTERVAL_SEC = 25;

export class FeedSessionTracker {
    constructor({ sessionKey, pageUrl, pageContext, sendSingle, sendBatch }) {
        this.sessionKey = sessionKey;
        this.pageUrl = pageUrl;
        this.pageContext = pageContext;
        this.sendSingle = sendSingle;
        this.sendBatch = sendBatch;

        // Map<cardId, { id, platform, medium, source, title, body, imageUrl, url, dwell, lastSentDwell }>
        this.cards = new Map();
        this.elementIds = new WeakMap();
        this.visibleElements = new Set();

        this.lastScrollAt = 0;
        this.lastScrollY = window.scrollY || 0;
        this.ticksSinceFlush = 0;

        this.intersectionObserver = null;
        this.mutationObserver = null;
        this.onScroll = this.handleScroll.bind(this);
    }

    start() {
        this.intersectionObserver = new IntersectionObserver(
            (entries) => {
                for (const entry of entries) {
                    if (entry.isIntersecting) {
                        this.visibleElements.add(entry.target);
                    } else {
                        this.visibleElements.delete(entry.target);
                    }
                }
            },
            {
                root: null,
                rootMargin: '-12% 0px -12% 0px',
                threshold: 0.01,
            }
        );

        this.scanCards();

        this.mutationObserver = new MutationObserver(() => {
            this.scanCards();
        });
        if (document.body) {
            this.mutationObserver.observe(document.body, { childList: true, subtree: true });
        }

        window.addEventListener('scroll', this.onScroll, { passive: true });
    }

    stop() {
        this.intersectionObserver?.disconnect();
        this.mutationObserver?.disconnect();
        window.removeEventListener('scroll', this.onScroll);
        this.visibleElements.clear();
    }

    handleScroll() {
        const y = window.scrollY || 0;
        const delta = Math.abs(y - this.lastScrollY);
        this.lastScrollY = y;
        if (delta > 180) {
            this.lastScrollAt = Date.now();
        }
    }

    scanCards() {
        if (!this.intersectionObserver) return;
        const elements = queryFeedCardElements(this.pageContext.platform);
        for (const el of elements) {
            if (!this.elementIds.has(el)) {
                this.elementIds.set(el, '');
                this.intersectionObserver.observe(el);
            }
        }
    }

    tick(maxScrollDepth) {
        if ((Date.now() - this.lastScrollAt) < 550) return;

        const vh = window.innerHeight || 800;
        const bandTop = vh * 0.12;
        const bandBottom = vh * 0.88;
        const bandHeight = bandBottom - bandTop;

        const activeMatches = [];
        for (const el of this.visibleElements) {
            if (!el.isConnected) {
                this.visibleElements.delete(el);
                continue;
            }
            const rect = el.getBoundingClientRect();
            if (rect.height < 30 || rect.bottom <= bandTop || rect.top >= bandBottom) continue;

            const overlapTop = Math.max(rect.top, bandTop);
            const overlapBottom = Math.min(rect.bottom, bandBottom);
            const overlapPx = Math.max(0, overlapBottom - overlapTop);

            const cardCoverage = overlapPx / rect.height;
            const bandCoverage = overlapPx / bandHeight;
            const videoPlaying = Array.from(el.querySelectorAll('video')).some(
                (v) => !v.paused && !v.ended && v.readyState > 2
            );

            if (videoPlaying || cardCoverage >= 0.5 || bandCoverage >= 0.45) {
                activeMatches.push({
                    el,
                    score: (videoPlaying ? 1000 : 0) + overlapPx,
                    videoPlaying,
                });
            }
        }

        if (activeMatches.length === 0) return;

        activeMatches.sort((a, b) => b.score - a.score);
        const top = activeMatches[0];
        const winners = top.score >= bandHeight * 0.55 ? [top] : activeMatches.slice(0, 2);

        for (const { el, videoPlaying } of winners) {
            const extracted = extractFeedCard(el, this.pageContext);
            if (!extracted) continue;

            let record = this.cards.get(extracted.id);
            if (!record) {
                record = {
                    ...extracted,
                    dwell: 0,
                    lastSentDwell: 0,
                };
                this.cards.set(extracted.id, record);
            } else {
                if (extracted.body && extracted.body.length > (record.body?.length || 0)) {
                    record.body = extracted.body;
                }
                if (!record.imageUrl && extracted.imageUrl) {
                    record.imageUrl = extracted.imageUrl;
                }
                if (videoPlaying) {
                    record.medium = 'video';
                }
            }

            record.dwell += 1;

            // Emit deep cards (>=10s) right away so live dashboard updates immediately
            if (record.dwell === DEEP_DWELL_SEC) {
                const payload = this.toCardPayload(record, maxScrollDepth);
                record.lastSentDwell = record.dwell;
                this.sendSingle(payload, false);
            } else if (
                record.dwell > DEEP_DWELL_SEC &&
                (record.dwell - record.lastSentDwell) >= DEEP_HEARTBEAT_DELTA_SEC
            ) {
                const payload = this.toCardPayload(record, maxScrollDepth);
                record.lastSentDwell = record.dwell;
                this.sendSingle(payload, false);
            }
        }

        this.ticksSinceFlush += 1;
        if (this.ticksSinceFlush >= BATCH_FLUSH_INTERVAL_SEC) {
            this.ticksSinceFlush = 0;
            this.flushAll({ maxScrollDepth, force: false });
        }
    }

    toCardPayload(record, maxScrollDepth) {
        const fullText = [
            record.source ? `[${record.source}] ${record.title}` : record.title,
            record.body || '',
        ]
            .filter(Boolean)
            .join('\n\n');

        const wordCount = (record.body || record.title || '').split(/\s+/).filter(Boolean).length;
        const depth = record.dwell >= DEEP_DWELL_SEC ? 'deep' : 'skim';

        return {
            visitKey: `${this.sessionKey}:card:${record.id}`,
            url: record.url || this.pageUrl,
            title: record.title,
            text: fullText,
            discussionText: '',
            imageUrl: record.imageUrl || '',
            snippet: (record.body || record.title).slice(0, 500),
            siteName: record.platform,
            byline: record.source,
            publishedTime: '',
            wordCount,
            platform: record.platform,
            medium: record.medium,
            depth,
            source: record.source,
            dwellSeconds: record.dwell,
            scrollDepth: maxScrollDepth,
            reanalyze: false,
            timestamp: new Date().toISOString(),
        };
    }

    getPopupSummary() {
        let skimmed = 0;
        let deep = 0;
        let totalCardSec = 0;
        for (const c of this.cards.values()) {
            if (c.dwell >= DEEP_DWELL_SEC) {
                deep += 1;
                totalCardSec += c.dwell;
            } else if (c.dwell >= MIN_SKIM_DWELL_SEC) {
                skimmed += 1;
                totalCardSec += c.dwell;
            }
        }
        return {
            title: `${this.pageContext.defaultSource} (${deep} deep, ${skimmed} skimmed)`,
            url: this.pageUrl,
            platform: this.pageContext.platform,
            source: this.pageContext.defaultSource,
            dwellSeconds: totalCardSec,
        };
    }

    flushAll({ maxScrollDepth = 0, force = false } = {}) {
        const pendingPayloads = [];

        for (const record of this.cards.values()) {
            if (record.dwell >= MIN_SKIM_DWELL_SEC && record.dwell > record.lastSentDwell) {
                pendingPayloads.push(this.toCardPayload(record, maxScrollDepth));
                record.lastSentDwell = record.dwell;
            }
        }

        // If user clicked manual "Send Now" before 3s on a feed, grab top visible cards
        if (pendingPayloads.length === 0 && force) {
            const visibleNow = Array.from(this.visibleElements)
                .map((el) => extractFeedCard(el, this.pageContext))
                .filter(Boolean)
                .slice(0, 5);
            for (const c of visibleNow) {
                pendingPayloads.push(
                    this.toCardPayload({ ...c, dwell: MIN_SKIM_DWELL_SEC }, maxScrollDepth)
                );
            }
        }

        if (pendingPayloads.length === 0) {
            return Promise.resolve({ skipped: true });
        }

        return this.sendBatch(pendingPayloads, force);
    }
}
