import { useState, useEffect, useCallback, useMemo } from 'react';
import Papa from 'papaparse';

export const PRESET_DATASETS = [
  { id: 'lucy', label: 'Lucy: Doomscroller', file: 'lucy_doomscroller_day.csv' },
  { id: 'alyssa', label: 'Alyssa: Echo Chamber', file: 'alyssa_echochamber_day.csv' },
  { id: 'elizabeth', label: 'Elizabeth: Sovereign Mind', file: 'elizabeth_sovereign_day.csv' },
];

const DEFAULT_PRESET = PRESET_DATASETS[0];

function inferDemoQuality(row) {
  if (row.content_quality) return row.content_quality.trim().toLowerCase();
  const cat = (row.category || '').toLowerCase();
  const med = (row.medium || '').toLowerCase();
  const tone = (row.tone || '').toLowerCase();
  const sec = Number(row.seconds) || 0;

  if (cat === 'tech' && sec >= 360) return 'deep_analysis';
  if (cat === 'tech') return 'tutorial';
  if (med === 'feed' && tone === 'negative' && sec <= 240) return 'rage_bait';
  if (med === 'feed' && sec <= 150) return 'clickbait';
  if (med === 'forum') return 'discussion';
  if (cat === 'entertainment') return 'entertainment';
  if (med === 'video' && tone === 'negative') return 'opinion';
  return 'reporting';
}

function inferDemoNutrition(quality, depth, tone, novelty) {
  const baseMap = {
    deep_analysis: 9,
    tutorial: 9,
    reporting: 7,
    discussion: 6,
    opinion: 5,
    entertainment: 5,
    meme: 3,
    clickbait: 2,
    rage_bait: 1,
  };
  let s = baseMap[quality] ?? 6;
  if (depth === 'skim' && s > 6) s -= 1;
  if (tone === 'negative' && (quality === 'rage_bait' || quality === 'clickbait')) s -= 1;
  if (novelty < 0.25) s -= 2;
  return Math.max(1, Math.min(10, s));
}

function parseCSV(text) {
  const { data, errors } = Papa.parse(text, {
    header: true,
    skipEmptyLines: true,
    dynamicTyping: false,
  });

  if (errors.length) {
    console.warn('CSV parse warnings:', errors);
  }

  // Track subject repetition to synthesize realistic story clusters & novelty scores in demo mode
  const subjectIds = new Map();
  const subjectSeenCount = new Map();
  let nextId = 1;

  return data.map((raw) => {
    const id = nextId++;
    const seconds = parseInt(raw.seconds, 10) || 0;
    const subject = (raw.primary_subject || '').trim();
    const seen = subjectSeenCount.get(subject) || 0;
    subjectSeenCount.set(subject, seen + 1);

    if (subject && !subjectIds.has(subject)) {
      subjectIds.set(subject, id);
    }
    const clusterId = subject ? subjectIds.get(subject) : id;
    const novelty = Math.max(0.08, 1.0 - seen * 0.22);
    const depth = seconds < 60 ? 'skim' : 'deep';
    const baseRow = {
      id,
      timestamp: (raw.timestamp || '').trim(),
      platform: (raw.platform || '').trim() || 'Web',
      medium: (raw.medium || '').trim() || 'article',
      depth,
      source: (raw.source || '').trim(),
      primary_subject: subject,
      title: subject,
      url: '',
      category: (raw.category || 'uncategorized').trim().toLowerCase(),
      tone: (raw.tone || 'neutral').trim().toLowerCase(),
      discussion_tone: (raw.medium || '').trim() === 'forum' && (raw.tone || '').trim() === 'negative' ? 'toxic' : 'n/a',
      lean: (raw.lean || 'n/a').trim().toLowerCase(),
      story_cluster_id: clusterId,
      novelty_score: novelty,
      seconds,
    };
    const quality = inferDemoQuality(baseRow);
    return {
      ...baseRow,
      content_quality: quality,
      nutrition_score: inferDemoNutrition(quality, depth, baseRow.tone, novelty),
    };
  });
}

export function useDemoData() {
  const [rows, setRows] = useState([]);
  const [fileName, setFileName] = useState('');
  const [selectedPresetId, setSelectedPresetId] = useState(DEFAULT_PRESET.id);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState(null);

  const loadPreset = useCallback(async (presetId) => {
    const preset = PRESET_DATASETS.find((p) => p.id === presetId);
    if (!preset) return;

    setLoading(true);
    setError(null);
    setSelectedPresetId(preset.id);
    setFileName(preset.file);

    try {
      const res = await fetch(`./test_data/${preset.file}`);
      if (!res.ok) throw new Error(`Failed to load ${preset.file} (${res.status})`);
      const text = await res.text();
      setRows(parseCSV(text));
    } catch (err) {
      setError(err.message);
    } finally {
      setLoading(false);
    }
  }, []);

  const loadFile = useCallback((file) => {
    setLoading(true);
    setError(null);
    setSelectedPresetId('custom');
    setFileName(file.name);

    const reader = new FileReader();
    reader.onload = (e) => {
      try {
        setRows(parseCSV(e.target.result));
      } catch (err) {
        setError(err.message);
      } finally {
        setLoading(false);
      }
    };
    reader.onerror = () => {
      setError('Failed to read file');
      setLoading(false);
    };
    reader.readAsText(file);
  }, []);

  useEffect(() => {
    loadPreset(DEFAULT_PRESET.id);
  }, [loadPreset]);

  const storyClusters = useMemo(() => {
    const groups = new Map();
    rows.forEach((r) => {
      const cid = r.story_cluster_id || r.id;
      if (!groups.has(cid)) {
        groups.set(cid, {
          cluster_id: cid,
          subject: r.primary_subject,
          category: r.category,
          visit_count: 0,
          total_seconds: 0,
          platforms: new Set(),
          sources: new Set(),
          leans: new Set(),
          tones: {},
          noveltySum: 0,
        });
      }
      const g = groups.get(cid);
      g.visit_count += 1;
      g.total_seconds += r.seconds || 0;
      if (r.platform) g.platforms.add(r.platform);
      if (r.source) g.sources.add(r.source);
      if (r.lean && r.lean !== 'n/a') g.leans.add(r.lean);
      g.tones[r.tone] = (g.tones[r.tone] || 0) + (r.seconds || 1);
      g.noveltySum += r.novelty_score ?? 1.0;
    });

    return Array.from(groups.values())
      .filter((g) => g.visit_count >= 2)
      .map((g) => ({
        cluster_id: g.cluster_id,
        subject: g.subject,
        category: g.category,
        visit_count: g.visit_count,
        total_seconds: g.total_seconds,
        platforms: Array.from(g.platforms),
        sources: Array.from(g.sources),
        leans: Array.from(g.leans),
        dominant_tone: Object.entries(g.tones).sort((a, b) => b[1] - a[1])[0]?.[0] || 'neutral',
        avg_novelty: g.noveltySum / g.visit_count,
      }))
      .sort((a, b) => b.total_seconds - a.total_seconds)
      .slice(0, 8);
  }, [rows]);

  return { rows, storyClusters, fileName, selectedPresetId, loading, error, loadPreset, loadFile };
}
