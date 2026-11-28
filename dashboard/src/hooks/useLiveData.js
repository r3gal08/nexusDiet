import { useState, useEffect, useCallback } from 'react';

const LS_BACKEND_KEY = 'nexusdiet_backend_url';
const LS_API_KEY = 'nexusdiet_api_key';

export function normalizeBaseUrl(raw) {
  let base = (raw || 'http://localhost:3000').trim().replace(/\/+$/, '');
  if (!base.startsWith('http://') && !base.startsWith('https://')) {
    if (base === 'localhost' || base === '127.0.0.1') {
      base = `http://${base}:3000`;
    } else if (base.startsWith('localhost:') || base.startsWith('127.0.0.1:')) {
      base = `http://${base}`;
    } else {
      base = `https://${base}`;
    }
  }
  return base;
}

async function loadStoredConfig() {
  const extChrome = globalThis.chrome;
  if (extChrome?.storage?.local) {
    try {
      const res = await new Promise((resolve) => {
        extChrome.storage.local.get(['backendIP', 'apiKey'], resolve);
      });
      return {
        backendUrl: normalizeBaseUrl(res.backendIP || 'http://localhost:3000'),
        apiKey: (res.apiKey || '').trim(),
      };
    } catch {
      // Fall back to localStorage below
    }
  }
  return {
    backendUrl: normalizeBaseUrl(localStorage.getItem(LS_BACKEND_KEY) || 'http://localhost:3000'),
    apiKey: (localStorage.getItem(LS_API_KEY) || '').trim(),
  };
}

async function saveStoredConfig(backendUrl, apiKey) {
  const cleanUrl = (backendUrl || '').trim();
  const cleanKey = (apiKey || '').trim();

  const extChrome = globalThis.chrome;
  if (extChrome?.storage?.local) {
    try {
      extChrome.storage.local.set({ backendIP: cleanUrl, apiKey: cleanKey });
    } catch {
      // ignore
    }
  }
  try {
    localStorage.setItem(LS_BACKEND_KEY, cleanUrl);
    localStorage.setItem(LS_API_KEY, cleanKey);
  } catch {
    // ignore
  }
}

/**
 * Hook for fetching live diet rows from the Go backend (/api/visits).
 */
export function useLiveData(days = 7) {
  const [rows, setRows] = useState([]);
  const [totalCount, setTotalCount] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState(null);
  const [config, setConfig] = useState({ backendUrl: 'http://localhost:3000', apiKey: '' });
  const [configLoaded, setConfigLoaded] = useState(false);

  useEffect(() => {
    loadStoredConfig().then((cfg) => {
      setConfig(cfg);
      setConfigLoaded(true);
    });
  }, []);

  const fetchVisits = useCallback(async (overrideCfg = null) => {
    const activeCfg = overrideCfg || config;
    const baseUrl = normalizeBaseUrl(activeCfg.backendUrl);

    setLoading(true);
    setError(null);

    try {
      const headers = {};
      if (activeCfg.apiKey) {
        headers['Authorization'] = `Bearer ${activeCfg.apiKey}`;
      }

      const params = new URLSearchParams({ limit: '500' });
      if (days > 0) {
        params.set('days', String(days));
      }

      const response = await fetch(`${baseUrl}/api/visits?${params.toString()}`, { headers });
      if (response.status === 401) {
        throw new Error('Unauthorized (401) — check your API Key in Connection Settings.');
      }
      if (!response.ok) {
        throw new Error(`Backend returned HTTP ${response.status}`);
      }

      const data = await response.json();
      const normalized = (data.visits || []).map((v) => ({
        id: v.id,
        timestamp: v.timestamp || '',
        platform: v.platform || 'Web',
        medium: v.medium || 'article',
        source: v.source || '',
        primary_subject: v.primary_subject || v.title || 'Untitled',
        title: v.title || v.primary_subject || 'Untitled',
        url: v.url || '',
        category: (v.category || 'uncategorized').toLowerCase(),
        tone: (v.tone || 'neutral').toLowerCase(),
        lean: (v.lean || 'n/a').toLowerCase(),
        seconds: Number(v.seconds) || 0,
        scroll_depth: Number(v.scroll_depth) || 0,
        word_count: Number(v.word_count) || 0,
        analysis_status: v.analysis_status || 'completed',
      }));

      setRows(normalized);
      setTotalCount(data.total || normalized.length);
    } catch (err) {
      setError(err.message || 'Failed to connect to backend');
    } finally {
      setLoading(false);
    }
  }, [config, days]);

  useEffect(() => {
    if (configLoaded) {
      fetchVisits();
    }
  }, [configLoaded, fetchVisits]);

  const updateConfig = useCallback(async (backendUrl, apiKey) => {
    const next = {
      backendUrl: normalizeBaseUrl(backendUrl),
      apiKey: (apiKey || '').trim(),
    };
    await saveStoredConfig(next.backendUrl, next.apiKey);
    setConfig(next);
    fetchVisits(next);
  }, [fetchVisits]);

  return {
    rows,
    totalCount,
    loading,
    error,
    config,
    refresh: () => fetchVisits(),
    updateConfig,
  };
}
