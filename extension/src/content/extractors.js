// Platform-aware page mode detection, single-page extractors (with separated comment discussion),
// and feed-card extractors (with meme/screenshot image URL detection for GPU vision).
import { Readability } from '@mozilla/readability';

const PSEUDO_SUBREDDITS = new Set(['popular', 'all', 'friends', 'mod', 'home']);
const FB_CHROME_LABELS = new Set([
    'like', 'comment', 'share', 'send', 'see more', 'most relevant', 'all comments',
    'write a comment…', 'follow', 'join', 'sponsored', 'reels',
]);

export function shouldSkipAutoSend(urlStr) {
    try {
        const u = new URL(urlStr);
        const host = u.hostname.replace(/^www\./, '').toLowerCase();
        const path = u.pathname.toLowerCase();

        if (
            host === 'localhost' ||
            host === '127.0.0.1' ||
            host.endsWith('.local') ||
            /^192\.168\./.test(host) ||
            /^10\./.test(host) ||
            /^172\.(1[6-9]|2\d|3[0-1])\./.test(host)
        ) {
            return true;
        }

        if (
            (host.startsWith('google.') && path === '/search') ||
            (host === 'bing.com' && path === '/search') ||
            (host === 'duckduckgo.com' && u.searchParams.has('q')) ||
            (host === 'search.brave.com' && path === '/search') ||
            (host === 'kagi.com' && path === '/search')
        ) {
            return true;
        }

        if (
            host === 'mail.google.com' ||
            host === 'calendar.google.com' ||
            host === 'drive.google.com' ||
            host === 'outlook.live.com' ||
            host === 'outlook.office.com' ||
            host === 'mail.proton.me'
        ) {
            return true;
        }

        if (/^\/(login|signin|sign-in|signup|oauth|auth|checkout|cart)(\/|$)/.test(path)) {
            return true;
        }

        return false;
    } catch {
        return false;
    }
}

export function getNormalizedPathKey(urlStr) {
    try {
        const u = new URL(urlStr);
        const host = u.hostname.replace(/^www\./, '').toLowerCase();
        if (host.includes('youtube.com')) {
            const v = u.searchParams.get('v');
            const q = u.searchParams.get('search_query');
            if (v) return `${u.origin}${u.pathname}?v=${v}`;
            if (q) return `${u.origin}${u.pathname}?search_query=${q}`;
            return `${u.origin}${u.pathname}`;
        }
        return `${u.origin}${u.pathname}${u.search}`;
    } catch {
        return urlStr;
    }
}

export function detectRedditSubreddit(loc = window.location) {
    const subMatch = loc.pathname.match(/^\/r\/([^/]+)/i);
    if (subMatch) {
        const raw = subMatch[1];
        const lower = raw.toLowerCase();
        if (lower === 'popular') return 'Reddit Popular';
        if (lower === 'all') return 'Reddit All';
        if (!PSEUDO_SUBREDDITS.has(lower)) return `r/${raw}`;
    }

    const shredditHeader = document.querySelector('shreddit-subreddit-header[prefixed-name]');
    if (shredditHeader?.getAttribute('prefixed-name')) {
        return shredditHeader.getAttribute('prefixed-name').trim();
    }

    const postEl = document.querySelector('shreddit-post[subreddit-prefixed-name]');
    if (postEl?.getAttribute('subreddit-prefixed-name') && loc.pathname.includes('/comments/')) {
        return postEl.getAttribute('subreddit-prefixed-name').trim();
    }

    const oldSub = document.querySelector('.redditname a')?.textContent?.trim();
    if (oldSub) {
        return oldSub.startsWith('r/') ? oldSub : `r/${oldSub}`;
    }

    return 'Reddit Front Page';
}

export function detectFacebookSource(loc = window.location) {
    const path = loc.pathname;
    if (path.startsWith('/groups/')) {
        const groupHeading =
            document.querySelector('h1 a[href*="/groups/"]')?.textContent ||
            document.querySelector('div[role="main"] h1')?.textContent ||
            '';
        const clean = groupHeading.replace(/\s+/g, ' ').trim();
        if (clean && clean.toLowerCase() !== 'groups' && clean.length < 80) {
            return `FB Group: ${clean}`;
        }
        const slug = path.split('/')[2];
        if (slug && !/^\d+$/.test(slug)) {
            return `FB Group: ${slug}`;
        }
    }

    if (path !== '/' && path !== '/home.php' && !path.startsWith('/watch') && !path.startsWith('/reel')) {
        const pageHeading = document.querySelector('div[role="main"] h1')?.textContent?.trim();
        if (pageHeading && pageHeading.length < 70 && pageHeading.toLowerCase() !== 'facebook') {
            return pageHeading;
        }
    }

    return 'Facebook Feed';
}

export function detectPageContext(loc = window.location) {
    const host = loc.hostname.replace(/^www\./, '').toLowerCase();
    const path = loc.pathname;

    if (host === 'reddit.com' || host === 'old.reddit.com' || host.endsWith('.reddit.com')) {
        if (/^\/(submit|settings|message|chat|prefs)(\/|$)/i.test(path)) {
            return { platform: 'Reddit', mode: 'ignore', defaultMedium: 'feed', defaultSource: 'Reddit' };
        }
        const subSource = detectRedditSubreddit(loc);
        if (path.includes('/comments/')) {
            return { platform: 'Reddit', mode: 'single', defaultMedium: 'forum', defaultSource: subSource };
        }
        return { platform: 'Reddit', mode: 'feed', defaultMedium: 'feed', defaultSource: subSource };
    }

    if (host === 'youtube.com' || host === 'm.youtube.com') {
        if (/^\/(account|reporthistory|paid_memberships)(\/|$)/i.test(path)) {
            return { platform: 'YouTube', mode: 'ignore', defaultMedium: 'feed', defaultSource: 'YouTube' };
        }
        if (path === '/watch' && loc.search.includes('v=')) {
            return { platform: 'YouTube', mode: 'single', defaultMedium: 'video', defaultSource: 'YouTube' };
        }
        if (path.startsWith('/shorts/')) {
            return { platform: 'YouTube', mode: 'shorts', defaultMedium: 'video', defaultSource: 'YouTube Shorts' };
        }
        return { platform: 'YouTube', mode: 'feed', defaultMedium: 'feed', defaultSource: 'YouTube' };
    }

    if (host === 'facebook.com' || host === 'm.facebook.com' || host === 'web.facebook.com' || host === 'fb.com') {
        if (/^\/(messages|notifications|friends|marketplace|settings|bookmarks|gaming|events)(\/|$)/i.test(path)) {
            return { platform: 'Facebook', mode: 'ignore', defaultMedium: 'feed', defaultSource: 'Facebook' };
        }
        const fbSource = detectFacebookSource(loc);
        const isSingleVideo =
            (path.startsWith('/watch') && loc.search.includes('v=')) ||
            path.startsWith('/reel/') ||
            path.includes('/videos/');
        if (isSingleVideo) {
            return { platform: 'Facebook', mode: 'single', defaultMedium: 'video', defaultSource: fbSource };
        }
        const isPermalink =
            path.includes('/posts/') ||
            path === '/permalink.php' ||
            path === '/story.php' ||
            path.startsWith('/photo');
        if (isPermalink) {
            const med = path.startsWith('/groups/') ? 'forum' : 'feed';
            return { platform: 'Facebook', mode: 'single', defaultMedium: med, defaultSource: fbSource };
        }
        return { platform: 'Facebook', mode: 'feed', defaultMedium: 'feed', defaultSource: fbSource };
    }

    if (host === 'x.com' || host === 'twitter.com' || host === 'mobile.twitter.com') {
        if (/^\/(messages|notifications|settings|i\/flow)(\/|$)/i.test(path)) {
            return { platform: 'X', mode: 'ignore', defaultMedium: 'feed', defaultSource: 'X' };
        }
        if (path.includes('/status/')) {
            return { platform: 'X', mode: 'single', defaultMedium: 'feed', defaultSource: 'X' };
        }
        return { platform: 'X', mode: 'feed', defaultMedium: 'feed', defaultSource: 'X Feed' };
    }

    if (host === 'instagram.com') {
        if (path.startsWith('/p/') || path.startsWith('/reel/')) {
            return { platform: 'Instagram', mode: 'single', defaultMedium: path.startsWith('/reel/') ? 'video' : 'feed', defaultSource: 'Instagram' };
        }
        return { platform: 'Instagram', mode: 'feed', defaultMedium: 'feed', defaultSource: 'Instagram' };
    }

    if (host === 'news.ycombinator.com') {
        if (path.startsWith('/item')) {
            return { platform: 'Web', mode: 'single', defaultMedium: 'forum', defaultSource: 'Hacker News' };
        }
        return { platform: 'Web', mode: 'feed', defaultMedium: 'feed', defaultSource: 'Hacker News' };
    }
    if (host === 'lobste.rs') {
        if (path.startsWith('/s/')) {
            return { platform: 'Web', mode: 'single', defaultMedium: 'forum', defaultSource: 'Lobsters' };
        }
        return { platform: 'Web', mode: 'feed', defaultMedium: 'feed', defaultSource: 'Lobsters' };
    }

    return { platform: 'Web', mode: 'single', defaultMedium: 'article', defaultSource: host };
}

export function isYouTubeAdPlaying() {
    if (!window.location.hostname.includes('youtube.com')) return false;
    return Boolean(document.querySelector('#movie_player.ad-showing, .html5-video-player.ad-showing'));
}

/**
 * Find the primary content image inside a container (ignoring tiny avatars/icons/emojis) for VLM reading.
 */
function findPrimaryContentImage(root) {
    if (!root) return '';
    const imgs = Array.from(root.querySelectorAll('img[src^="http"]'));
    let bestUrl = '';
    let bestArea = 0;

    for (const img of imgs) {
        const src = img.currentSrc || img.src || '';
        if (!src || src.includes('emoji') || src.includes('avatar') || src.includes('icon')) continue;
        const w = Math.max(img.naturalWidth || 0, img.width || 0);
        const h = Math.max(img.naturalHeight || 0, img.height || 0);
        if (w < 200 || h < 140) continue;
        const area = w * h;
        if (area > bestArea) {
            bestArea = area;
            bestUrl = src;
        }
    }
    return bestUrl;
}

export function extractSinglePageData(ctx) {
    const host = window.location.hostname.replace(/^www\./, '').toLowerCase();
    const path = window.location.pathname;

    // 1. YouTube Watch or Short
    if (ctx.platform === 'YouTube') {
        if (path.startsWith('/shorts/')) {
            const activeRenderer =
                document.querySelector('ytd-reel-video-renderer[is-active]') ||
                document.querySelector('ytd-reel-video-renderer');
            const title = (
                activeRenderer?.querySelector('h2.title, yt-formatted-string.ytd-reel-player-header-renderer, [class*="Title"]')?.textContent ||
                document.title.replace(/\s*-\s*YouTube$/, '')
            ).trim();
            const channel = (
                activeRenderer?.querySelector('ytd-channel-name a, #channel-name a, a[href^="/@"]')?.textContent ||
                'YouTube Shorts'
            ).trim();

            return {
                platform: 'YouTube',
                medium: 'video',
                source: channel,
                title: title || 'YouTube Short',
                text: `${title}\nCreator: ${channel}`.trim(),
                discussionText: '',
                imageUrl: '',
                snippet: title,
                siteName: 'YouTube',
                byline: channel,
                publishedTime: '',
            };
        }

        const titleEl =
            document.querySelector('h1.ytd-watch-metadata yt-formatted-string') ||
            document.querySelector('h1.ytd-video-primary-info-renderer') ||
            document.querySelector('meta[name="title"]');
        const channelEl =
            document.querySelector('#owner #channel-name a') ||
            document.querySelector('ytd-watch-metadata ytd-channel-name a') ||
            document.querySelector('#channel-name yt-formatted-string a') ||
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
        ).replace(/\s+/g, ' ').trim();

        const topComments = Array.from(document.querySelectorAll('ytd-comment-thread-renderer #content-text'))
            .slice(0, 12)
            .map((el) => el.textContent.replace(/\s+/g, ' ').trim())
            .filter((c) => c.length > 10);

        return {
            platform: 'YouTube',
            medium: 'video',
            source,
            title,
            text: [title, desc].filter(Boolean).join('\n\n').slice(0, 8000),
            discussionText: topComments.join('\n- ').slice(0, 3500),
            imageUrl: '',
            snippet: desc.slice(0, 500) || title,
            siteName: 'YouTube',
            byline: source,
            publishedTime: document.querySelector('meta[itemprop="datePublished"]')?.getAttribute('content') || '',
        };
    }

    // 2. Reddit Thread (/comments/) — keeps post text and comment-section discussion separate!
    if (ctx.platform === 'Reddit') {
        const source = detectRedditSubreddit(window.location);
        const postEl = document.querySelector('shreddit-post');
        const titleEl =
            postEl ||
            document.querySelector('shreddit-title') ||
            document.querySelector('h1[slot="title"]') ||
            document.querySelector('a.title') ||
            document.querySelector('h1');

        const title = (
            postEl?.getAttribute?.('post-title') ||
            titleEl?.getAttribute?.('title') ||
            titleEl?.textContent ||
            document.title
        ).trim();

        const postBody = (
            document.querySelector('shreddit-post [slot="text-body"]')?.innerText ||
            document.querySelector('div[data-test-id="post-content"]')?.innerText ||
            document.querySelector('.expando .usertext-body')?.innerText ||
            ''
        ).trim();

        const comments = Array.from(
            document.querySelectorAll('shreddit-comment [slot="comment"], div[data-testid="comment"], .comment .usertext-body')
        )
            .slice(0, 15)
            .map((el) => el.innerText.replace(/\s+/g, ' ').trim())
            .filter((c) => c.length > 15);

        const imageUrl = findPrimaryContentImage(postEl || document.querySelector('main') || document.body);
        const primaryText = [`[${source}] ${title}`, postBody].filter(Boolean).join('\n\n').slice(0, 8000);

        return {
            platform: 'Reddit',
            medium: 'forum',
            source,
            title,
            text: primaryText,
            discussionText: comments.join('\n- ').slice(0, 4000),
            imageUrl,
            snippet: (postBody || comments[0] || title).replace(/\s+/g, ' ').trim().slice(0, 500),
            siteName: 'Reddit',
            byline: postEl?.getAttribute?.('author') || '',
            publishedTime:
                postEl?.getAttribute?.('created-timestamp') ||
                document.querySelector('time')?.getAttribute('datetime') ||
                '',
        };
    }

    // 3. Facebook Single Video / Reel / Post Permalink
    if (ctx.platform === 'Facebook') {
        const main = document.querySelector('div[role="main"]') || document.body;
        const author =
            main.querySelector('h2 a, h3 a, strong a[role="link"]')?.textContent?.trim() ||
            detectFacebookSource(window.location);
        const blocks = Array.from(main.querySelectorAll('[data-ad-preview="message"], [data-ad-comet-preview="message"], [dir="auto"]'))
            .map((el) => el.innerText?.replace(/\s+/g, ' ').trim() || '')
            .filter((t) => t.length > 15 && !FB_CHROME_LABELS.has(t.toLowerCase()));
        const uniqueBlocks = [...new Set(blocks)].slice(0, 10);
        const bodyText = uniqueBlocks.join('\n\n').slice(0, 6000);
        const rawDocTitle = document.title.replace(/^\(\d+\)\s*/, '').replace(/\s*\|\s*Facebook$/i, '').trim();
        const title = (uniqueBlocks[0]?.slice(0, 110) || rawDocTitle || `Facebook ${ctx.defaultMedium}`).trim();
        const imageUrl = findPrimaryContentImage(main);

        return {
            platform: 'Facebook',
            medium: ctx.defaultMedium,
            source: author || 'Facebook',
            title,
            text: bodyText || title,
            discussionText: '',
            imageUrl,
            snippet: (bodyText || title).slice(0, 500),
            siteName: 'Facebook',
            byline: author,
            publishedTime: '',
        };
    }

    // 4. X / Twitter Single Status
    if (ctx.platform === 'X') {
        const handleMatch = path.match(/^\/([A-Za-z0-9_]{1,15})\//);
        const source = handleMatch ? `@${handleMatch[1]}` : 'X';
        const tweets = Array.from(document.querySelectorAll('article [data-testid="tweetText"]'))
            .slice(0, 10)
            .map((el) => el.innerText.trim())
            .filter(Boolean);
        const primary = tweets[0] || document.title;
        const replies = tweets.slice(1).join('\n- ');
        const imageUrl = findPrimaryContentImage(document.querySelector('article'));

        return {
            platform: 'X',
            medium: 'feed',
            source,
            title: primary.slice(0, 120),
            text: primary,
            discussionText: replies.slice(0, 3000),
            imageUrl,
            snippet: primary.replace(/\s+/g, ' ').slice(0, 500),
            siteName: 'X',
            byline: source,
            publishedTime: document.querySelector('article time')?.getAttribute('datetime') || '',
        };
    }

    // 5. General Web / Hacker News / Lobsters
    if (host === 'news.ycombinator.com' && path.startsWith('/item')) {
        const title = (document.querySelector('.titleline > a')?.textContent || document.title).trim();
        const opText = (document.querySelector('.toptext')?.innerText || '').trim();
        const comments = Array.from(document.querySelectorAll('.commtext'))
            .slice(0, 15)
            .map((c) => c.innerText.replace(/\s+/g, ' ').trim())
            .filter((c) => c.length > 20);
        return {
            platform: 'Web',
            medium: 'forum',
            source: 'Hacker News',
            title,
            text: [title, opText].filter(Boolean).join('\n\n'),
            discussionText: comments.join('\n- ').slice(0, 4000),
            imageUrl: '',
            snippet: (opText || comments[0] || title).slice(0, 500),
            siteName: 'Hacker News',
            byline: '',
            publishedTime: '',
        };
    }

    const docClone = document.cloneNode(true);
    let article = null;
    try {
        article = new Readability(docClone).parse();
    } catch {
        article = null;
    }

    const text = (article?.textContent || document.body?.innerText || '').trim().slice(0, 12000);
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

    return {
        platform: ctx.platform || 'Web',
        medium: ctx.defaultMedium || 'article',
        source: ctx.defaultSource !== host ? ctx.defaultSource : (siteName || host),
        title,
        text,
        discussionText: '',
        imageUrl: '',
        snippet,
        siteName,
        byline,
        publishedTime,
    };
}

function toAbsoluteUrl(href) {
    if (!href) return window.location.href;
    try {
        return new URL(href, window.location.origin).href;
    } catch {
        return window.location.href;
    }
}

function simpleHash(str) {
    let h = 0;
    for (let i = 0; i < str.length; i++) {
        h = ((h << 5) - h + str.charCodeAt(i)) | 0;
    }
    return Math.abs(h).toString(36);
}

export function queryFeedCardElements(platform) {
    switch (platform) {
        case 'Reddit':
            return Array.from(document.querySelectorAll('shreddit-post, div[data-testid="post-container"], div.thing.link'));
        case 'Facebook': {
            const articles = Array.from(document.querySelectorAll('div[role="article"]')).filter((el) => {
                if (el.parentElement?.closest('[role="article"]')) return false;
                const label = (el.getAttribute('aria-label') || '').toLowerCase();
                if (label.startsWith('comment') || label.startsWith('reply')) return false;
                return true;
            });
            if (articles.length > 0) return articles;
            return Array.from(document.querySelectorAll('div[role="feed"] > div')).filter(
                (el) => (el.innerText?.trim().length || 0) > 40
            );
        }
        case 'YouTube':
            return Array.from(
                document.querySelectorAll('ytd-rich-item-renderer, ytd-video-renderer, ytd-grid-video-renderer')
            );
        case 'X':
            return Array.from(document.querySelectorAll('article[data-testid="tweet"]'));
        default: {
            const host = window.location.hostname.replace(/^www\./, '').toLowerCase();
            if (host === 'news.ycombinator.com') return Array.from(document.querySelectorAll('tr.athing'));
            if (host === 'lobste.rs') return Array.from(document.querySelectorAll('li.story'));
            return [];
        }
    }
}

export function extractFeedCard(el, ctx) {
    const platform = ctx.platform;

    // 1. Reddit card (captures subreddit + image URL for memes/screenshots!)
    if (platform === 'Reddit') {
        const tag = el.tagName.toLowerCase();
        if (tag === 'shreddit-ad-post' || el.hasAttribute('promoted') || el.classList.contains('promoted')) {
            return null;
        }

        const title = (
            el.getAttribute('post-title') ||
            el.querySelector('[slot="title"], h3, a.title')?.textContent ||
            ''
        ).replace(/\s+/g, ' ').trim();
        if (!title) return null;

        let sub = (
            el.getAttribute('subreddit-prefixed-name') ||
            el.getAttribute('data-subreddit-prefixed') ||
            el.querySelector('a[data-click-id="subreddit"], a[href^="/r/"]')?.textContent ||
            ''
        ).trim();
        if (sub && !sub.startsWith('r/') && !sub.startsWith('u/')) {
            sub = `r/${sub.replace(/^\/+r\//, '')}`;
        }
        if (!sub) sub = ctx.defaultSource || 'Reddit';

        const rawPermalink =
            el.getAttribute('permalink') ||
            el.getAttribute('data-permalink') ||
            el.querySelector('a[slot="full-post-link"], a[data-click-id="body"], a.comments')?.getAttribute('href') ||
            '';
        const url = toAbsoluteUrl(rawPermalink);

        const body = (
            el.querySelector('[slot="text-body"], .expando .usertext-body, [data-click-id="text"]')?.innerText ||
            ''
        ).replace(/\s+/g, ' ').trim().slice(0, 3000);

        const hasVideo =
            el.getAttribute('post-type') === 'video' ||
            Boolean(el.querySelector('shreddit-player, video'));

        const imageUrl = !hasVideo ? findPrimaryContentImage(el) : '';
        const id = el.getAttribute('id') || el.getAttribute('data-fullname') || simpleHash(url + title);

        return {
            id,
            platform: 'Reddit',
            medium: hasVideo ? 'video' : 'feed',
            source: sub,
            title,
            body,
            imageUrl,
            url,
        };
    }

    // 2. Facebook card (captures Group/Author + meme/screenshot image URL!)
    if (platform === 'Facebook') {
        const spans = Array.from(el.querySelectorAll('span, a[role="link"]')).slice(0, 25);
        if (spans.some((s) => s.textContent?.trim() === 'Sponsored')) return null;

        const authorLink = el.querySelector('h2 a, h3 a, h4 a, strong a[role="link"]');
        const author = (authorLink?.textContent || '').replace(/\s+/g, ' ').trim();
        const source =
            ctx.defaultSource && ctx.defaultSource.startsWith('FB Group:')
                ? (author ? `${ctx.defaultSource} (${author})` : ctx.defaultSource)
                : (author || ctx.defaultSource || 'Facebook');

        const msgNodes = Array.from(
            el.querySelectorAll('[data-ad-preview="message"], [data-ad-comet-preview="message"], div[dir="auto"]')
        );
        const paragraphs = msgNodes
            .map((n) => n.innerText?.replace(/\s+/g, ' ').trim() || '')
            .filter((t) => t.length > 10 && !FB_CHROME_LABELS.has(t.toLowerCase()));
        const deduped = [...new Set(paragraphs)].slice(0, 6);
        const body = deduped.join('\n').slice(0, 3000);

        const hasVideo = Boolean(el.querySelector('video'));
        const imageUrl = !hasVideo ? findPrimaryContentImage(el) : '';
        if (!body && !hasVideo && !imageUrl) return null;

        const title = body
            ? (body.length > 100 ? `${body.slice(0, 97)}...` : body)
            : `${hasVideo ? 'Video' : 'Image post'} by ${source}`;

        const permEl = el.querySelector(
            'a[href*="/posts/"], a[href*="/permalink"], a[href*="/videos/"], a[href*="/reel/"], a[href*="story_fbid="]'
        );
        const rawHref = permEl?.getAttribute('href')?.split('?__cft__')[0] || '';
        const url = rawHref ? toAbsoluteUrl(rawHref) : window.location.href;
        const id = simpleHash(`${source}:${title.slice(0, 80)}:${imageUrl.slice(-30)}`);

        return {
            id,
            platform: 'Facebook',
            medium: hasVideo ? 'video' : 'feed',
            source,
            title,
            body,
            imageUrl,
            url,
        };
    }

    // 3. YouTube feed tile
    if (platform === 'YouTube') {
        if (el.querySelector('ytd-ad-slot-renderer, ytd-in-feed-ad-layout-renderer, [is-ad]')) return null;
        const titleEl = el.querySelector('#video-title, a#video-title-link');
        const title = (titleEl?.textContent || titleEl?.getAttribute?.('title') || '').replace(/\s+/g, ' ').trim();
        if (!title) return null;

        const channel = (
            el.querySelector('#channel-name a, ytd-channel-name a, #text.ytd-channel-name')?.textContent ||
            'YouTube'
        ).replace(/\s+/g, ' ').trim();

        const rawHref = el.querySelector('a#video-title-link, a#video-title, a#thumbnail')?.getAttribute('href') || '';
        const url = toAbsoluteUrl(rawHref);
        const previewPlaying = Array.from(el.querySelectorAll('video')).some((v) => !v.paused && v.readyState > 2);

        return {
            id: simpleHash(url + title),
            platform: 'YouTube',
            medium: previewPlaying ? 'video' : 'feed',
            source: channel,
            title,
            body: '',
            imageUrl: '',
            url,
        };
    }

    // 4. X / Twitter card
    if (platform === 'X') {
        const spans = Array.from(el.querySelectorAll('span')).slice(-6);
        if (spans.some((s) => s.textContent?.trim() === 'Ad')) return null;

        const body = (el.querySelector('[data-testid="tweetText"]')?.innerText || '').replace(/\s+/g, ' ').trim();
        const imageUrl = findPrimaryContentImage(el);
        if (!body && !imageUrl) return null;

        const userLink = el.querySelector('[data-testid="User-Name"] a[href^="/"]');
        const handle = userLink?.getAttribute('href')?.replace(/^\//, '').split('/')[0];
        const source = handle ? `@${handle}` : 'X';
        const statusHref = el.querySelector('a[href*="/status/"]')?.getAttribute('href') || '';
        const url = statusHref ? toAbsoluteUrl(statusHref) : window.location.href;
        const title = body ? (body.length > 100 ? `${body.slice(0, 97)}...` : body) : `Image post by ${source}`;

        return {
            id: simpleHash(url + title),
            platform: 'X',
            medium: el.querySelector('video') ? 'video' : 'feed',
            source,
            title,
            body,
            imageUrl,
            url,
        };
    }

    // 5. Hacker News / Lobsters row
    const titleEl = el.querySelector('.titleline > a, .u-url');
    const title = (titleEl?.textContent || '').trim();
    if (!title) return null;
    const url = toAbsoluteUrl(titleEl?.getAttribute('href') || '');
    return {
        id: el.getAttribute('id') || simpleHash(url + title),
        platform: 'Web',
        medium: 'feed',
        source: ctx.defaultSource || 'Web',
        title,
        body: '',
        imageUrl: '',
        url,
    };
}
