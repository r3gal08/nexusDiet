/**
 * Extract local hour (0-23) from either CSV ("YYYY-MM-DD HH:MM") or ISO-8601 timestamps.
 */
export function parseHour(timestamp) {
  if (!timestamp) return null;
  if (timestamp.includes('T')) {
    const d = new Date(timestamp);
    return Number.isNaN(d.getTime()) ? null : d.getHours();
  }
  const parts = timestamp.split(' ');
  if (parts.length >= 2) {
    const h = parseInt(parts[1].split(':')[0], 10);
    return Number.isNaN(h) ? null : h;
  }
  return null;
}

/**
 * Generate insight cards from diet rows.
 *
 * Returns an array of { icon, headline, body } objects.
 * Designed so LLM-generated narrative digests can later augment or replace it cleanly.
 */
export function generateInsights(rows) {
  if (!rows || rows.length === 0) return [];

  const totalSec = rows.reduce((s, r) => s + (r.seconds || 0), 0);
  if (totalSec === 0) return [];

  const insights = [];

  // ── 1. Tone dominance ──────────────────────────────────────────────
  const toneSec = {};
  rows.forEach((r) => {
    const t = r.tone || 'neutral';
    toneSec[t] = (toneSec[t] || 0) + (r.seconds || 0);
  });

  const dominantTone = Object.entries(toneSec).sort((a, b) => b[1] - a[1])[0];
  const dominantPct = Math.round((dominantTone[1] / totalSec) * 100);

  if (dominantPct >= 50) {
    insights.push({
      icon: dominantTone[0] === 'negative' ? '⚠️' : dominantTone[0] === 'positive' ? '🌟' : '📊',
      headline: `${dominantPct}% of your tracked time was ${dominantTone[0]}`,
      body:
        dominantTone[0] === 'negative'
          ? 'Most of what you consumed carried a negative tone. Consider balancing with constructive or solution-oriented sources.'
          : dominantTone[0] === 'positive'
            ? 'Your feed leaned positive — a relatively upbeat and constructive information diet.'
            : 'Your feed was mostly neutral — factual and low-drama.',
    });
  }

  // ── 2. Evening spike (after 8 pm) ──────────────────────────────────
  const eveningRows = rows.filter((r) => {
    const hour = parseHour(r.timestamp);
    return hour !== null && hour >= 20;
  });
  const eveningSec = eveningRows.reduce((s, r) => s + (r.seconds || 0), 0);
  const eveningNegSec = eveningRows
    .filter((r) => r.tone === 'negative')
    .reduce((s, r) => s + (r.seconds || 0), 0);

  const eveningPct = Math.round((eveningSec / totalSec) * 100);
  if (eveningPct >= 20) {
    const allNeg = eveningSec > 0 && eveningNegSec === eveningSec;
    insights.push({
      icon: '🌙',
      headline: `${eveningPct}% of your attention came after 8 pm${allNeg ? ', all of it negative' : ''}`,
      body: allNeg
        ? 'Late-night doomscrolling is real. Everything you consumed after 8 pm was negative — that can affect sleep and mood.'
        : `A significant chunk of your attention happened late at night. ${
            eveningNegSec > eveningSec / 2
              ? 'Most of it carried a negative tone.'
              : 'The emotional tone was mixed.'
          }`,
    });
  }

  // ── 3. Ideological lean / echo-chamber check ───────────────────────
  const leanRows = rows.filter((r) => r.lean && r.lean !== 'n/a');
  if (leanRows.length >= 3) {
    const leanSec = {};
    let leanTotal = 0;
    leanRows.forEach((r) => {
      const sec = r.seconds || 0;
      leanSec[r.lean] = (leanSec[r.lean] || 0) + sec;
      leanTotal += sec;
    });
    const sortedLeans = Object.entries(leanSec).sort((a, b) => b[1] - a[1]);
    const topLean = sortedLeans[0];
    const topLeanPct = leanTotal ? Math.round((topLean[1] / leanTotal) * 100) : 0;

    if (topLeanPct >= 75 && topLean[0] !== 'center') {
      insights.push({
        icon: '🪞',
        headline: `${topLeanPct}% of political/news coverage leaned ${topLean[0]}`,
        body: `Across ${leanRows.length} leaning items, your perspective was heavily skewed ${topLean[0]}. Adding a center or opposing source on key stories can reduce blindspots.`,
      });
    } else if (sortedLeans.length >= 3 && topLeanPct <= 60) {
      insights.push({
        icon: '🧭',
        headline: 'Balanced multi-perspective news diet',
        body: `You read across left, center, and right sources (${leanRows.length} news items) without getting trapped in a single framing.`,
      });
    }
  }

  // ── 4. Repeated subject loop detection ─────────────────────────────
  const subjectCounts = {};
  const subjectSec = {};
  rows.forEach((r) => {
    const subj = (r.primary_subject || '').trim();
    if (!subj) return;
    subjectCounts[subj] = (subjectCounts[subj] || 0) + 1;
    subjectSec[subj] = (subjectSec[subj] || 0) + (r.seconds || 0);
  });

  const topSubject = Object.entries(subjectCounts).sort((a, b) => b[1] - a[1])[0];
  if (topSubject && topSubject[1] >= 4) {
    const subjPct = Math.round((subjectSec[topSubject[0]] / totalSec) * 100);
    insights.push({
      icon: '🔁',
      headline: `Returned to "${topSubject[0]}" ${topSubject[1]} times (${subjPct}%)`,
      body: 'High repetition on a single topic can indicate either intentional deep study or a compulsive refresh loop — check whether each visit added new signal.',
    });
  }

  // ── 5. Top categories concentration ────────────────────────────────
  const catSec = {};
  rows.forEach((r) => {
    const c = r.category || 'uncategorized';
    catSec[c] = (catSec[c] || 0) + (r.seconds || 0);
  });

  const sorted = Object.entries(catSec).sort((a, b) => b[1] - a[1]);
  const top2 = sorted.slice(0, 2);
  const top2Sec = top2.reduce((s, [, v]) => s + v, 0);
  const top2Pct = Math.round((top2Sec / totalSec) * 100);

  if (top2Pct >= 65 && sorted.length >= 2) {
    const label = top2.map(([name]) => name).join(' and ');
    insights.push({
      icon: '🎯',
      headline: `${top2Pct}% of your attention went to ${label}`,
      body: 'Your focus was heavily concentrated in just two categories. Mixing in broader topics can spark fresh connections.',
    });
  }

  return insights;
}
