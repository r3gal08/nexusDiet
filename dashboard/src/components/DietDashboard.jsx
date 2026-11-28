import { useMemo, useRef, useState } from 'react';
import {
  BarChart, Bar, XAxis, YAxis, CartesianGrid, Tooltip as RechartsTooltip,
  ResponsiveContainer, PieChart, Pie, Cell, Legend,
} from 'recharts';
import {
  Activity, Upload, RefreshCw, Settings, ArrowUpRight, Search, Sparkles,
} from 'lucide-react';
import { PRESET_DATASETS } from '../demo/useDemoData';
import { generateInsights, parseHour } from '../demo/insights';

/* ── Palette constants ──────────────────────────────────────────── */
const TONE_COLORS = {
  negative: '#ef4444',
  neutral:  '#f59e0b',
  positive: '#10b981',
};

const PLATFORM_COLORS = {
  Web:       '#3b82f6',
  Reddit:    '#f97316',
  YouTube:   '#ef4444',
  X:         '#06b6d4',
  Instagram: '#ec4899',
  Bluesky:   '#38bdf8',
  TikTok:    '#a855f7',
};
const getPlatformColor = (p) => PLATFORM_COLORS[p] || '#8b5cf6';

const CATEGORY_COLORS = {
  news:          '#3b82f6',
  climate:       '#10b981',
  finance:       '#f59e0b',
  tech:          '#8b5cf6',
  science:       '#06b6d4',
  entertainment: '#ec4899',
  lifestyle:     '#14b8a6',
  sports:        '#f97316',
  history:       '#a855f7',
  uncategorized: '#6b7280',
};
const catColor = (cat) => CATEGORY_COLORS[(cat || '').toLowerCase()] || '#6b7280';

const LEAN_COLORS = {
  left:   '#3b82f6',
  center: '#a855f7',
  right:  '#ef4444',
};

const tooltipStyle = {
  backgroundColor: '#1f2937',
  border: '1px solid rgba(255,255,255,0.1)',
  borderRadius: '8px',
  color: '#f3f4f6',
};

const DATE_RANGES = [
  { label: 'Today', days: 1 },
  { label: '7 Days', days: 7 },
  { label: '30 Days', days: 30 },
  { label: 'All Time', days: 0 },
];

/* ── Format helpers ─────────────────────────────────────────────── */
function fmtDuration(sec) {
  if (!sec || sec < 1) return '<1m';
  if (sec < 60) return `${sec}s`;
  const m = Math.round(sec / 60);
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  const r = m % 60;
  return r ? `${h}h ${r}m` : `${h}h`;
}

function fmtTimestamp(ts) {
  if (!ts) return '—';
  if (ts.includes('T')) {
    const d = new Date(ts);
    if (!Number.isNaN(d.getTime())) {
      return d.toLocaleString(undefined, {
        month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit',
      });
    }
  }
  return ts;
}

function CustomTooltipBar({ active, payload, label }) {
  if (!active || !payload?.length) return null;
  return (
    <div style={{ ...tooltipStyle, padding: '10px 14px', fontSize: 13 }}>
      <p style={{ margin: 0, fontWeight: 600, textTransform: 'capitalize' }}>{label}</p>
      {payload.map((p) => (
        <p key={p.dataKey} style={{ margin: '4px 0 0', color: p.fill }}>
          {fmtDuration(p.value)}
        </p>
      ))}
    </div>
  );
}

function CustomTooltipTimeline({ active, payload, label }) {
  if (!active || !payload?.length) return null;
  return (
    <div style={{ ...tooltipStyle, padding: '10px 14px', fontSize: 13 }}>
      <p style={{ margin: 0, fontWeight: 600 }}>{label}:00</p>
      {payload.filter((p) => p.value > 0).map((p) => (
        <p key={p.dataKey} style={{ margin: '4px 0 0', color: p.fill, textTransform: 'capitalize' }}>
          {p.dataKey}: {fmtDuration(p.value)}
        </p>
      ))}
    </div>
  );
}

export default function DietDashboard({
  mode,
  onSwitchMode,
  rows,
  totalCount,
  loading,
  error,
  // Live-mode props
  days,
  onChangeDays,
  onRefresh,
  connectionConfig,
  onSaveConnection,
  // Demo-mode props
  selectedPresetId,
  fileName,
  onLoadPreset,
  onLoadFile,
}) {
  const fileRef = useRef(null);
  const [showSettings, setShowSettings] = useState(false);
  const [draftUrl, setDraftUrl] = useState(connectionConfig?.backendUrl || 'http://localhost:3000');
  const [draftKey, setDraftKey] = useState(connectionConfig?.apiKey || '');

  // Feed table filter state
  const [searchQuery, setSearchQuery] = useState('');
  const [categoryFilter, setCategoryFilter] = useState('all');
  const [toneFilter, setToneFilter] = useState('all');
  const [platformFilter, setPlatformFilter] = useState('all');

  const openSettings = () => {
    setDraftUrl(connectionConfig?.backendUrl || 'http://localhost:3000');
    setDraftKey(connectionConfig?.apiKey || '');
    setShowSettings((s) => !s);
  };

  const handleSaveSettings = (e) => {
    e.preventDefault();
    onSaveConnection?.(draftUrl, draftKey);
    setShowSettings(false);
  };

  /* ── Derived aggregations ──────────────────────────────────────── */
  const totalSec = useMemo(() => rows.reduce((s, r) => s + (r.seconds || 0), 0), [rows]);

  const pendingCount = useMemo(
    () => rows.filter((r) => r.analysis_status === 'pending').length,
    [rows]
  );

  const categoryData = useMemo(() => {
    const map = {};
    rows.forEach((r) => {
      const cat = (r.category || 'uncategorized').toLowerCase();
      map[cat] = (map[cat] || 0) + (r.seconds || 0);
    });
    return Object.entries(map)
      .map(([name, value]) => ({ name, value }))
      .sort((a, b) => b.value - a.value);
  }, [rows]);

  const toneData = useMemo(() => {
    const map = {};
    rows.forEach((r) => {
      const t = (r.tone || 'neutral').toLowerCase();
      map[t] = (map[t] || 0) + (r.seconds || 0);
    });
    return Object.entries(map)
      .map(([name, value]) => ({ name, value }))
      .sort((a, b) => b.value - a.value);
  }, [rows]);

  const platformData = useMemo(() => {
    const map = {};
    rows.forEach((r) => {
      const p = r.platform || 'Web';
      map[p] = (map[p] || 0) + (r.seconds || 0);
    });
    return Object.entries(map)
      .map(([name, value]) => ({ name, value }))
      .sort((a, b) => b.value - a.value);
  }, [rows]);

  const leanBreakdown = useMemo(() => {
    const map = { left: 0, center: 0, right: 0 };
    let total = 0;
    let count = 0;
    rows.forEach((r) => {
      const l = (r.lean || 'n/a').toLowerCase();
      if (l === 'left' || l === 'center' || l === 'right') {
        const sec = r.seconds || 0;
        map[l] += sec;
        total += sec;
        count += 1;
      }
    });
    return { map, total, count };
  }, [rows]);

  const hourlyData = useMemo(() => {
    if (!rows.length) return [];
    const buckets = {};
    rows.forEach((r) => {
      const hour = parseHour(r.timestamp);
      if (hour === null) return;
      if (!buckets[hour]) buckets[hour] = { hour, negative: 0, neutral: 0, positive: 0 };
      const t = r.tone === 'negative' || r.tone === 'positive' ? r.tone : 'neutral';
      buckets[hour][t] += (r.seconds || 0);
    });
    const hours = Object.keys(buckets).map(Number);
    if (!hours.length) return [];
    const minH = Math.min(...hours);
    const maxH = Math.max(...hours);
    const result = [];
    for (let h = minH; h <= maxH; h++) {
      result.push(buckets[h] || { hour: h, negative: 0, neutral: 0, positive: 0 });
    }
    return result;
  }, [rows]);

  const insights = useMemo(() => generateInsights(rows), [rows]);

  const filteredRows = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return rows.filter((r) => {
      if (categoryFilter !== 'all' && (r.category || 'uncategorized') !== categoryFilter) return false;
      if (toneFilter !== 'all' && (r.tone || 'neutral') !== toneFilter) return false;
      if (platformFilter !== 'all' && (r.platform || 'Web') !== platformFilter) return false;
      if (q) {
        const hay = `${r.primary_subject || ''} ${r.title || ''} ${r.source || ''} ${r.url || ''}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [rows, searchQuery, categoryFilter, toneFilter, platformFilter]);

  return (
    <div className="dashboard-container">
      {/* ── Header ───────────────────────────────────────────────── */}
      <header className="header" style={{ justifyContent: 'space-between', flexWrap: 'wrap', gap: 16 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 14, flexWrap: 'wrap' }}>
          <Activity size={32} color="#3b82f6" />
          <h1>Nexus Diet</h1>
          <div className="mode-toggle" role="tablist">
            <button
              className={`mode-toggle-btn ${mode === 'live' ? 'active' : ''}`}
              onClick={() => onSwitchMode('live')}
            >
              Live
            </button>
            <button
              className={`mode-toggle-btn ${mode === 'demo' ? 'active' : ''}`}
              onClick={() => onSwitchMode('demo')}
            >
              Sample Data
            </button>
          </div>
          {mode === 'live' && pendingCount > 0 && (
            <span className="pending-badge" title="Ollama is classifying these items in the background">
              <Sparkles size={12} /> {pendingCount} analyzing
            </span>
          )}
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap' }}>
          {mode === 'live' ? (
            <>
              <div className="range-group">
                {DATE_RANGES.map((r) => (
                  <button
                    key={r.days}
                    className={`range-btn ${days === r.days ? 'active' : ''}`}
                    onClick={() => onChangeDays(r.days)}
                  >
                    {r.label}
                  </button>
                ))}
              </div>
              <button className="demo-btn demo-btn-ghost" onClick={onRefresh} title="Refresh live data">
                <RefreshCw size={14} /> Refresh
              </button>
              <button className="demo-btn demo-btn-ghost" onClick={openSettings} title="Backend URL & API Key">
                <Settings size={14} />
              </button>
            </>
          ) : (
            <>
              <select
                className="demo-select"
                value={selectedPresetId}
                onChange={(e) => {
                  if (e.target.value !== 'custom') {
                    onLoadPreset(e.target.value);
                  }
                }}
              >
                {PRESET_DATASETS.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.label}
                  </option>
                ))}
                {selectedPresetId === 'custom' && (
                  <option value="custom" disabled>
                    Custom: {fileName}
                  </option>
                )}
              </select>
              <input
                ref={fileRef}
                type="file"
                accept=".csv"
                style={{ display: 'none' }}
                onChange={(e) => e.target.files?.[0] && onLoadFile(e.target.files[0])}
              />
              <button className="demo-btn" onClick={() => fileRef.current?.click()} title="Upload custom CSV">
                <Upload size={14} /> Upload CSV
              </button>
            </>
          )}
        </div>
      </header>

      {/* ── Collapsible Connection Settings (Live Mode) ─────────── */}
      {mode === 'live' && showSettings && (
        <form className="glass-panel settings-bar" onSubmit={handleSaveSettings}>
          <div className="settings-field">
            <label>Backend URL</label>
            <input
              type="text"
              value={draftUrl}
              onChange={(e) => setDraftUrl(e.target.value)}
              placeholder="http://localhost:3000 or your-domain.duckdns.org"
            />
          </div>
          <div className="settings-field">
            <label>API Key (Optional)</label>
            <input
              type="password"
              value={draftKey}
              onChange={(e) => setDraftKey(e.target.value)}
              placeholder="Matches backend API_KEY"
            />
          </div>
          <div style={{ display: 'flex', gap: 8, alignSelf: 'flex-end' }}>
            <button type="submit" className="demo-btn">Save & Reconnect</button>
            <button type="button" className="demo-btn demo-btn-ghost" onClick={() => setShowSettings(false)}>
              Cancel
            </button>
          </div>
        </form>
      )}

      {/* ── Loading / Error / Empty States ──────────────────────── */}
      {loading ? (
        <div className="loading-state">
          <div className="spinner"></div>
          <p>{mode === 'live' ? 'Loading your information diet…' : 'Loading sample data…'}</p>
        </div>
      ) : error ? (
        <div className="glass-panel error-state" style={{ height: 'auto' }}>
          <Activity size={44} />
          <p style={{ margin: 0, fontWeight: 600 }}>Could not load data: {error}</p>
          <p style={{ fontSize: 13, color: '#9ca3af', margin: 0 }}>
            Make sure the Go backend is running at <code>{connectionConfig?.backendUrl}</code> or switch to Sample Data.
          </p>
          <div style={{ display: 'flex', gap: 10, marginTop: 8 }}>
            {mode === 'live' && (
              <>
                <button className="demo-btn" onClick={onRefresh}>Retry</button>
                <button className="demo-btn demo-btn-ghost" onClick={openSettings}>Connection Settings</button>
                <button className="demo-btn" onClick={() => onSwitchMode('demo')}>
                  📊 Explore Sample Data
                </button>
              </>
            )}
          </div>
        </div>
      ) : rows.length === 0 ? (
        <div className="glass-panel empty-state" style={{ height: 'auto' }}>
          <Activity size={44} />
          <p style={{ margin: 0, fontWeight: 500 }}>No visits recorded for this time window yet.</p>
          <p style={{ fontSize: 13, color: '#9ca3af', margin: 0 }}>
            Browse with the Nexus Diet extension enabled (or click &ldquo;Send Now&rdquo; in the popup), or explore Sample Data.
          </p>
          <div style={{ display: 'flex', gap: 10, marginTop: 8 }}>
            <button className="demo-btn" onClick={() => onSwitchMode('demo')}>
              📊 Try Sample Data
            </button>
            {days > 0 && (
              <button className="demo-btn demo-btn-ghost" onClick={() => onChangeDays(0)}>
                Show All Time
              </button>
            )}
          </div>
        </div>
      ) : (
        <>
          {/* ── Stat Cards ──────────────────────────────────────── */}
          <div className="stats-grid">
            <div className="glass-panel stat-card">
              <div className="stat-label">⏱ Total Tracked</div>
              <div className="stat-value">{fmtDuration(totalSec)}</div>
            </div>
            <div className="glass-panel stat-card">
              <div className="stat-label">📚 Entries {mode === 'live' && totalCount > rows.length ? `(of ${totalCount})` : ''}</div>
              <div className="stat-value">{rows.length}</div>
            </div>
            <div className="glass-panel stat-card">
              <div className="stat-label">📡 Platforms</div>
              <div className="stat-value">{platformData.length}</div>
            </div>
            <div className="glass-panel stat-card">
              <div className="stat-label">🏷 Unique Sources</div>
              <div className="stat-value">
                {new Set(rows.map((r) => r.source).filter(Boolean)).size}
              </div>
            </div>
          </div>

          <div className="main-content">
            {/* ── 1. Time by Category ───────────────────────────── */}
            <div className="glass-panel" style={{ padding: 24 }}>
              <div className="chart-title-inline">Time by Category</div>
              <ResponsiveContainer width="100%" height={Math.max(180, categoryData.length * 46 + 32)}>
                <BarChart
                  data={categoryData}
                  layout="vertical"
                  margin={{ top: 8, right: 30, left: 10, bottom: 8 }}
                >
                  <CartesianGrid strokeDasharray="3 3" stroke="rgba(255,255,255,0.06)" horizontal={false} />
                  <XAxis
                    type="number"
                    tickFormatter={fmtDuration}
                    tick={{ fill: '#9ca3af', fontSize: 12 }}
                    axisLine={false}
                    tickLine={false}
                  />
                  <YAxis
                    dataKey="name"
                    type="category"
                    width={110}
                    tick={{ fill: '#f3f4f6', fontSize: 13, textTransform: 'capitalize' }}
                    axisLine={false}
                    tickLine={false}
                  />
                  <RechartsTooltip
                    content={<CustomTooltipBar />}
                    cursor={{ fill: 'rgba(255,255,255,0.04)' }}
                  />
                  <Bar dataKey="value" radius={[0, 6, 6, 0]} barSize={26}>
                    {categoryData.map((entry) => (
                      <Cell key={entry.name} fill={catColor(entry.name)} />
                    ))}
                  </Bar>
                </BarChart>
              </ResponsiveContainer>
            </div>

            {/* ── 2. Tone & Platform Donuts ─────────────────────── */}
            <div className="demo-row">
              <div className="glass-panel demo-col-chart">
                <div className="chart-title-inline">Tone Breakdown</div>
                <ResponsiveContainer width="100%" height={280}>
                  <PieChart>
                    <Pie
                      data={toneData}
                      cx="50%"
                      cy="50%"
                      innerRadius={70}
                      outerRadius={110}
                      paddingAngle={4}
                      dataKey="value"
                      stroke="none"
                    >
                      {toneData.map((entry) => (
                        <Cell key={entry.name} fill={TONE_COLORS[entry.name] || '#6b7280'} />
                      ))}
                    </Pie>
                    <RechartsTooltip
                      formatter={(val) => fmtDuration(val)}
                      contentStyle={tooltipStyle}
                      itemStyle={{ color: '#f3f4f6' }}
                    />
                    <Legend
                      formatter={(value) => {
                        const item = toneData.find((d) => d.name === value);
                        const pct = totalSec ? Math.round(((item?.value || 0) / totalSec) * 100) : 0;
                        return `${value} (${pct}%)`;
                      }}
                      wrapperStyle={{ fontSize: 13, color: '#9ca3af', textTransform: 'capitalize' }}
                    />
                  </PieChart>
                </ResponsiveContainer>
              </div>

              <div className="glass-panel demo-col-chart">
                <div className="chart-title-inline">Platform Breakdown</div>
                <ResponsiveContainer width="100%" height={280}>
                  <PieChart>
                    <Pie
                      data={platformData}
                      cx="50%"
                      cy="50%"
                      innerRadius={70}
                      outerRadius={110}
                      paddingAngle={4}
                      dataKey="value"
                      stroke="none"
                    >
                      {platformData.map((entry) => (
                        <Cell key={entry.name} fill={getPlatformColor(entry.name)} />
                      ))}
                    </Pie>
                    <RechartsTooltip
                      formatter={(val) => fmtDuration(val)}
                      contentStyle={tooltipStyle}
                      itemStyle={{ color: '#f3f4f6' }}
                    />
                    <Legend
                      formatter={(value) => {
                        const item = platformData.find((d) => d.name === value);
                        const pct = totalSec ? Math.round(((item?.value || 0) / totalSec) * 100) : 0;
                        return `${value} (${pct}%)`;
                      }}
                      wrapperStyle={{ fontSize: 13, color: '#9ca3af' }}
                    />
                  </PieChart>
                </ResponsiveContainer>
              </div>
            </div>

            {/* ── 3. Perspective / Lean Balance (when political/news items exist) ── */}
            {leanBreakdown.total > 0 && (
              <div className="glass-panel" style={{ padding: 24 }}>
                <div className="chart-title-inline" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <span>Perspective Balance (News & Commentary)</span>
                  <span style={{ fontSize: 12, color: '#9ca3af', fontWeight: 400 }}>
                    {leanBreakdown.count} rated {leanBreakdown.count === 1 ? 'item' : 'items'}
                  </span>
                </div>
                <div className="lean-bar">
                  {(['left', 'center', 'right']).map((side) => {
                    const val = leanBreakdown.map[side];
                    const pct = Math.round((val / leanBreakdown.total) * 100);
                    if (pct === 0) return null;
                    return (
                      <div
                        key={side}
                        className="lean-segment"
                        style={{ width: `${pct}%`, backgroundColor: LEAN_COLORS[side] }}
                        title={`${side}: ${pct}% (${fmtDuration(val)})`}
                      >
                        {pct >= 10 ? `${side} ${pct}%` : ''}
                      </div>
                    );
                  })}
                </div>
                <div className="lean-legend">
                  {(['left', 'center', 'right']).map((side) => {
                    const val = leanBreakdown.map[side];
                    const pct = Math.round((val / leanBreakdown.total) * 100);
                    return (
                      <span key={side} className="lean-legend-item">
                        <span className="lean-dot" style={{ backgroundColor: LEAN_COLORS[side] }} />
                        <span style={{ textTransform: 'capitalize' }}>{side}</span>: {pct}% ({fmtDuration(val)})
                      </span>
                    );
                  })}
                </div>
              </div>
            )}

            {/* ── 4. Key Insights ───────────────────────────────── */}
            {insights.length > 0 && (
              <div className="glass-panel" style={{ padding: 24 }}>
                <div className="chart-title-inline">Key Insights</div>
                <div className="demo-insights-grid">
                  {insights.map((ins, i) => (
                    <div key={i} className="glass-panel insight-card">
                      <span className="insight-icon">{ins.icon}</span>
                      <div>
                        <div className="insight-headline">{ins.headline}</div>
                        <div className="insight-body">{ins.body}</div>
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            )}

            {/* ── 5. Hourly Emotional Timeline ──────────────────── */}
            {hourlyData.length > 0 && (
              <div className="glass-panel" style={{ padding: 24 }}>
                <div className="chart-title-inline">Hourly Timeline (by Tone)</div>
                <ResponsiveContainer width="100%" height={290}>
                  <BarChart data={hourlyData} margin={{ top: 8, right: 20, left: 10, bottom: 8 }}>
                    <CartesianGrid strokeDasharray="3 3" stroke="rgba(255,255,255,0.06)" vertical={false} />
                    <XAxis
                      dataKey="hour"
                      tickFormatter={(h) => `${h}:00`}
                      tick={{ fill: '#9ca3af', fontSize: 12 }}
                      axisLine={false}
                      tickLine={false}
                    />
                    <YAxis
                      tickFormatter={fmtDuration}
                      tick={{ fill: '#9ca3af', fontSize: 12 }}
                      axisLine={false}
                      tickLine={false}
                    />
                    <RechartsTooltip
                      content={<CustomTooltipTimeline />}
                      cursor={{ fill: 'rgba(255,255,255,0.04)' }}
                    />
                    <Bar dataKey="negative" stackId="tone" fill={TONE_COLORS.negative} barSize={30} />
                    <Bar dataKey="neutral" stackId="tone" fill={TONE_COLORS.neutral} barSize={30} />
                    <Bar dataKey="positive" stackId="tone" fill={TONE_COLORS.positive} radius={[4, 4, 0, 0]} barSize={30} />
                    <Legend
                      wrapperStyle={{ fontSize: 13, color: '#9ca3af' }}
                      formatter={(value) => value.charAt(0).toUpperCase() + value.slice(1)}
                    />
                  </BarChart>
                </ResponsiveContainer>
              </div>
            )}

            {/* ── 6. Searchable / Filterable Consumption Feed ───── */}
            <div className="glass-panel table-container" style={{ padding: 24 }}>
              <div className="feed-header">
                <div className="chart-title-inline" style={{ marginBottom: 0 }}>
                  Consumption Log ({filteredRows.length})
                </div>
                <div className="feed-filters">
                  <div className="search-box">
                    <Search size={14} color="#9ca3af" />
                    <input
                      type="text"
                      placeholder="Filter title, subject, source…"
                      value={searchQuery}
                      onChange={(e) => setSearchQuery(e.target.value)}
                    />
                  </div>
                  <select className="demo-select" value={categoryFilter} onChange={(e) => setCategoryFilter(e.target.value)}>
                    <option value="all">All Categories</option>
                    {categoryData.map((c) => (
                      <option key={c.name} value={c.name}>{c.name}</option>
                    ))}
                  </select>
                  <select className="demo-select" value={toneFilter} onChange={(e) => setToneFilter(e.target.value)}>
                    <option value="all">All Tones</option>
                    <option value="positive">Positive</option>
                    <option value="neutral">Neutral</option>
                    <option value="negative">Negative</option>
                  </select>
                  <select className="demo-select" value={platformFilter} onChange={(e) => setPlatformFilter(e.target.value)}>
                    <option value="all">All Platforms</option>
                    {platformData.map((p) => (
                      <option key={p.name} value={p.name}>{p.name}</option>
                    ))}
                  </select>
                </div>
              </div>

              <table className="styled-table">
                <thead>
                  <tr>
                    <th>Subject / Item</th>
                    <th>Platform & Source</th>
                    <th>Category</th>
                    <th>Tone / Lean</th>
                    <th>Time</th>
                    <th>When</th>
                  </tr>
                </thead>
                <tbody>
                  {filteredRows.slice(0, 100).map((row, idx) => (
                    <tr key={row.id ?? idx}>
                      <td>
                        <span className="article-title">
                          {row.primary_subject || row.title || 'Untitled'}
                        </span>
                        {row.url ? (
                          <a href={row.url} target="_blank" rel="noreferrer" className="article-url">
                            {row.title && row.title !== row.primary_subject ? row.title : row.url}
                            <ArrowUpRight size={10} style={{ marginLeft: 3, display: 'inline' }} />
                          </a>
                        ) : (
                          row.medium && <span className="article-url" style={{ pointerEvents: 'none' }}>{row.medium}</span>
                        )}
                      </td>
                      <td>
                        <span style={{ color: getPlatformColor(row.platform), fontWeight: 500, fontSize: 13 }}>
                          {row.platform}
                        </span>
                        {row.source && row.source !== row.platform && (
                          <div style={{ fontSize: 12, color: '#9ca3af' }}>{row.source}</div>
                        )}
                      </td>
                      <td>
                        <span
                          className="category-tag"
                          style={{
                            color: catColor(row.category),
                            borderColor: `${catColor(row.category)}44`,
                            background: `${catColor(row.category)}14`,
                          }}
                        >
                          {row.category}
                        </span>
                      </td>
                      <td>
                        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                          <span
                            className="tone-pill"
                            style={{
                              color: TONE_COLORS[row.tone] || '#9ca3af',
                              borderColor: `${TONE_COLORS[row.tone] || '#6b7280'}44`,
                            }}
                          >
                            {row.tone}
                          </span>
                          {row.lean && row.lean !== 'n/a' && (
                            <span
                              className="tone-pill"
                              style={{
                                color: LEAN_COLORS[row.lean] || '#9ca3af',
                                borderColor: `${LEAN_COLORS[row.lean] || '#6b7280'}44`,
                              }}
                            >
                              {row.lean}
                            </span>
                          )}
                        </div>
                      </td>
                      <td className="timestamp">
                        {row.seconds > 0 ? fmtDuration(row.seconds) : '—'}
                        {row.scroll_depth > 0 && (
                          <div style={{ fontSize: 11, opacity: 0.7 }}>{row.scroll_depth}% read</div>
                        )}
                      </td>
                      <td className="timestamp">{fmtTimestamp(row.timestamp)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        </>
      )}
    </div>
  );
}
