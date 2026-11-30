import { useState } from 'react';
import { useLiveData } from './hooks/useLiveData';
import { useDemoData } from './demo/useDemoData';
import DietDashboard from './components/DietDashboard';
import './demo/demo.css';

function App() {
  const [mode, setMode] = useState('live');
  const [days, setDays] = useState(7);

  const live = useLiveData(days);
  const demo = useDemoData();

  if (mode === 'demo') {
    return (
      <DietDashboard
        mode="demo"
        onSwitchMode={setMode}
        rows={demo.rows}
        storyClusters={demo.storyClusters}
        totalCount={demo.rows.length}
        loading={demo.loading}
        error={demo.error}
        selectedPresetId={demo.selectedPresetId}
        fileName={demo.fileName}
        onLoadPreset={demo.loadPreset}
        onLoadFile={demo.loadFile}
      />
    );
  }

  return (
    <DietDashboard
      mode="live"
      onSwitchMode={setMode}
      rows={live.rows}
      storyClusters={live.storyClusters}
      aiInsights={live.aiInsights}
      aiInsightsLoading={live.aiInsightsLoading}
      onRegenerateInsights={live.regenerateInsights}
      totalCount={live.totalCount}
      loading={live.loading}
      error={live.error}
      days={days}
      onChangeDays={setDays}
      onRefresh={live.refresh}
      connectionConfig={live.config}
      onSaveConnection={live.updateConfig}
    />
  );
}

export default App;
