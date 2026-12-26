import { useEffect, useState } from 'react';
import { api, type MirrorTestResult, type Settings } from '../api';
import { usePrefs, type Locale, type ThemeMode } from '../i18n';
import { getCreateSwitchPref, setCreateSwitchPref } from '../utils';
import { ChevronDownIcon, ChevronUpIcon, CloseIcon, FolderIcon, GlobeIcon, HexIcon, SlidersIcon } from './Icons';

export type SettingsTab = 'general' | 'mirrors' | 'advanced';

interface Props {
  settings: Settings;
  initialTab?: SettingsTab;
  onClose: () => void;
  onSaved: (s: Settings) => void;
}

function Stepper({
  value,
  min,
  max,
  onChange,
}: {
  value: number;
  min: number;
  max: number;
  onChange: (v: number) => void;
}) {
  const clamp = (n: number) => Math.min(max, Math.max(min, Number.isFinite(n) ? n : min));
  return (
    <div className="th-stepper">
      <input
        type="number"
        min={min}
        max={max}
        value={value}
        onChange={(e) => onChange(clamp(Number(e.target.value)))}
      />
      <div className="th-stepper-btns">
        <button type="button" onClick={() => onChange(clamp(value + 1))} aria-label="+"><ChevronUpIcon size={10} /></button>
        <button type="button" onClick={() => onChange(clamp(value - 1))} aria-label="-"><ChevronDownIcon size={10} /></button>
      </div>
    </div>
  );
}

export default function SettingsModal({ settings, initialTab = 'general', onClose, onSaved }: Props) {
  const { t, locale, setLocale, theme, setTheme } = usePrefs();
  const [tab, setTab] = useState<SettingsTab>(initialTab);
  const [draft, setDraft] = useState<Settings>(() => ({
    ...settings,
    mirrors: [...(settings.mirrors || [])],
  }));
  const [mirrors, setMirrors] = useState<string[]>(() => [...(settings.mirrors || [])]);
  const [autoSwitch, setAutoSwitch] = useState<boolean>(() => getCreateSwitchPref());
  const [newMirror, setNewMirror] = useState('');
  const [testing, setTesting] = useState(false);
  const [testResults, setTestResults] = useState<Record<string, MirrorTestResult>>({});
  const [saving, setSaving] = useState(false);
  const [err, setErr] = useState('');

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !saving) onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose, saving]);

  const addMirror = () => {
    const v = newMirror.trim().replace(/\/+$/, '');
    if (!v) return;
    if (mirrors.includes(v)) {
      setErr(t('settings.mirrorDup'));
      return;
    }
    setErr('');
    setMirrors([...mirrors, v]);
    setNewMirror('');
  };

  const moveMirror = (idx: number, delta: number) => {
    const next = idx + delta;
    if (next < 0 || next >= mirrors.length) return;
    const list = [...mirrors];
    const [item] = list.splice(idx, 1);
    list.splice(next, 0, item);
    setMirrors(list);
  };

  const removeMirror = (idx: number) => {
    setMirrors(mirrors.filter((_, i) => i !== idx));
  };

  const runTest = async () => {
    setTesting(true);
    try {
      const res = await api.testMirrors(mirrors);
      const map: Record<string, MirrorTestResult> = {};
      for (const r of res || []) map[r.mirror] = r;
      setTestResults(map);
    } catch (e) {
      setErr(String(e));
    } finally {
      setTesting(false);
    }
  };

  const chooseDir = async () => {
    try {
      const dir = await api.chooseDirectory();
      if (dir) setDraft({ ...draft, defaultOutputDir: dir });
    } catch (e) {
      setErr(String(e));
    }
  };

  const chooseCacheDir = async () => {
    try {
      const dir = await api.chooseDirectory();
      if (dir) setDraft({ ...draft, cacheDir: dir });
    } catch (e) {
      setErr(String(e));
    }
  };

  const save = async () => {
    setSaving(true);
    setErr('');
    try {
      const saved = await api.saveSettings({ ...draft, mirrors });
      setCreateSwitchPref(autoSwitch);
      onSaved(saved);
      onClose();
    } catch (e) {
      setErr(String(e));
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="th-modal-mask" onClick={() => !saving && onClose()}>
      <div className="th-modal th-settings-modal" onClick={(e) => e.stopPropagation()}>
        <div className="th-modal-body th-set-body">
          <div className="th-set-tabs">
            <button type="button" className={`th-set-tab ${tab === 'general' ? 'active' : ''}`} onClick={() => setTab('general')}>
              <HexIcon />
              <span>{t('settings.tab.general')}</span>
            </button>
            <button type="button" className={`th-set-tab ${tab === 'mirrors' ? 'active' : ''}`} onClick={() => setTab('mirrors')}>
              <GlobeIcon />
              <span>{t('settings.tab.mirrors')}</span>
            </button>
            <button type="button" className={`th-set-tab ${tab === 'advanced' ? 'active' : ''}`} onClick={() => setTab('advanced')}>
              <SlidersIcon />
              <span>{t('settings.tab.advanced')}</span>
            </button>
          </div>

          <div className="th-set-content">
          {tab === 'general' && (
            <>
              <section className="th-set-sec">
                <div className="th-set-sec-label">{t('settings.generalLabel')}</div>
                <div className="th-set-sec-body">
                  <label className="th-check">
                    <input
                      type="checkbox"
                      checked={draft.autoStartUnfinished}
                      onChange={(e) => setDraft({ ...draft, autoStartUnfinished: e.target.checked })}
                    />
                    {t('settings.autoStartUnfinished')}
                  </label>
                  <label className="th-check">
                    <input
                      type="checkbox"
                      checked={autoSwitch}
                      onChange={(e) => {
                        setAutoSwitch(e.target.checked);
                        setCreateSwitchPref(e.target.checked);
                      }}
                    />
                    {t('settings.autoSwitchOnCreate')}
                  </label>
                </div>
              </section>

              <section className="th-set-sec">
                <div className="th-set-sec-label">{t('settings.langLabel')}</div>
                <div className="th-set-sec-body">
                  <div className="th-set-inline-row" style={{ gap: 22 }}>
                    {(['zh-CN', 'zh-TW', 'en-US'] as Locale[]).map((l) => (
                      <label className="th-radio" key={l}>
                        <input
                          type="radio"
                          name="locale"
                          checked={locale === l}
                          onChange={() => setLocale(l)}
                        />
                        {l === 'zh-CN' ? '简体中文' : l === 'zh-TW' ? '繁體中文' : 'English'}
                      </label>
                    ))}
                  </div>
                </div>
              </section>

              <section className="th-set-sec">
                <div className="th-set-sec-label">{t('settings.themeLabel')}</div>
                <div className="th-set-sec-body">
                  <div className="th-set-inline-row" style={{ gap: 22 }}>
                    {(['light', 'dark', 'system'] as ThemeMode[]).map((m) => (
                      <label className="th-radio" key={m}>
                        <input
                          type="radio"
                          name="theme"
                          checked={theme === m}
                          onChange={() => setTheme(m)}
                        />
                        {t(`theme.${m}`)}
                      </label>
                    ))}
                  </div>
                </div>
              </section>

              <section className="th-set-sec">
                <div className="th-set-sec-label">{t('settings.transferLabel')}</div>
                <div className="th-set-sec-body">
                  <div className="th-set-inline-row">
                    <span className="th-set-field-label">{t('settings.maxConcurrentTasks')}</span>
                    <Stepper
                      value={draft.maxConcurrentTasks}
                      min={1}
                      max={32}
                      onChange={(v) => setDraft({ ...draft, maxConcurrentTasks: v })}
                    />
                  </div>
                  <div className="th-set-inline-row">
                    <span className="th-set-field-label">{t('settings.workerPoolSize')}</span>
                    <Stepper
                      value={draft.workerPoolSize}
                      min={1}
                      max={128}
                      onChange={(v) => setDraft({ ...draft, workerPoolSize: v })}
                    />
                  </div>
                </div>
              </section>

              <section className="th-set-sec">
                <div className="th-set-sec-label">{t('settings.locationLabel')}</div>
                <div className="th-set-sec-body">
                  <div className="th-set-inline-row" style={{ flexWrap: 'nowrap' }}>
                    <div className="th-dir-capsule" title={draft.defaultOutputDir}>
                      <span className="th-dir-folder"><FolderIcon size={17} /></span>
                      <span>{draft.defaultOutputDir}</span>
                    </div>
                    <button type="button" className="th-btn th-btn-ghost" onClick={chooseDir}>
                      {t('settings.chooseDir')}
                    </button>
                  </div>
                  <label className="th-check">
                    <input
                      type="checkbox"
                      checked={draft.rememberLastDir}
                      onChange={(e) => setDraft({ ...draft, rememberLastDir: e.target.checked })}
                    />
                    {t('settings.rememberLastDir')}
                  </label>
                </div>
              </section>

              <section className="th-set-sec">
                <div className="th-set-sec-label">{t('settings.cacheLabel')}</div>
                <div className="th-set-sec-body">
                  <label className="th-check">
                    <input
                      type="checkbox"
                      checked={draft.cacheEnabled}
                      onChange={(e) => setDraft({ ...draft, cacheEnabled: e.target.checked })}
                    />
                    {t('settings.cacheEnabled')}
                  </label>
                  <fieldset disabled={!draft.cacheEnabled} className="th-set-fieldset">
                  <div className="th-set-inline-row" style={{ flexWrap: 'nowrap' }}>
                    <div className="th-dir-capsule" title={draft.cacheDir}>
                      <span className="th-dir-folder"><FolderIcon size={17} /></span>
                      <span>{draft.cacheDir}</span>
                    </div>
                    <button type="button" className="th-btn th-btn-ghost" onClick={chooseCacheDir}>
                      {t('settings.cacheDirBtn')}
                    </button>
                  </div>
                  <div className="th-set-inline-row">
                    <span className="th-set-field-label">{t('settings.cacheCleanIntervalLabel')}</span>
                    <Stepper
                      value={draft.cacheCleanIntervalMin}
                      min={1}
                      max={1440}
                      onChange={(v) => setDraft({ ...draft, cacheCleanIntervalMin: v })}
                    />
                  </div>
                  </fieldset>
                  <div style={{ fontSize: 12, color: 'var(--text-sub)', lineHeight: 1.6 }}>
                    {t('settings.cacheDirTip')}
                  </div>
                </div>
              </section>
            </>
          )}

          {tab === 'mirrors' && (
            <section className="th-set-sec" style={{ borderBottom: 'none' }}>
              <div className="th-set-sec-label">{t('settings.mirrorsLabel')}</div>
              <div className="th-set-sec-body">
                <div className="th-mirror-toolbar">
                  <span className="th-set-tip">{t('settings.mirrorsTip')}</span>
                  <button type="button" className="th-btn th-btn-ghost th-btn-sm" onClick={runTest} disabled={testing}>
                    {testing ? t('settings.testing') : t('settings.testBtn')}
                  </button>
                </div>
                <div className="th-mirror-list">
                  {mirrors.map((m, idx) => {
                    const r = testResults[m];
                    return (
                      <div className="th-mirror-row" key={m}>
                        <span className="th-mirror-order">{idx + 1}</span>
                        <span className="th-mirror-url" title={m}>{m}</span>
                        {r && (
                          <span className={`th-mirror-lat ${r.ok ? 'ok' : 'bad'}`} title={r.message}>
                            {r.ok ? t('settings.latencyOk', { ms: r.latencyMs }) : t('settings.latencyFail')}
                          </span>
                        )}
                        <button type="button" className="th-mini-btn" onClick={() => moveMirror(idx, -1)} disabled={idx === 0} title={t('settings.moveUp')}><ChevronUpIcon size={13} /></button>
                        <button type="button" className="th-mini-btn" onClick={() => moveMirror(idx, 1)} disabled={idx === mirrors.length - 1} title={t('settings.moveDown')}><ChevronDownIcon size={13} /></button>
                        <button type="button" className="th-mini-btn" onClick={() => removeMirror(idx)} title={t('settings.remove')}><CloseIcon size={13} /></button>
                      </div>
                    );
                  })}
                </div>
                <div className="th-mirror-add-row">
                  <input
                    className="th-input"
                    value={newMirror}
                    onChange={(e) => setNewMirror(e.target.value)}
                    onKeyDown={(e) => e.key === 'Enter' && addMirror()}
                    placeholder={t('settings.addMirrorPlaceholder')}
                  />
                  <button type="button" className="th-btn th-btn-ghost" onClick={addMirror}>{t('settings.addBtn')}</button>
                </div>
              </div>
            </section>
          )}

          {tab === 'advanced' && (
            <section className="th-set-sec" style={{ borderBottom: 'none' }}>
              <div className="th-set-sec-label">{t('settings.advancedLabel')}</div>
              <div className="th-set-sec-body">
                <div className="th-set-adv-grid">
                  <div className="th-set-adv-item">
                    <span className="th-set-field-label">{t('settings.chunkThresholdMB')}</span>
                    <Stepper value={draft.chunkThresholdMB} min={4} max={1024} onChange={(v) => setDraft({ ...draft, chunkThresholdMB: v })} />
                  </div>
                  <div className="th-set-adv-item">
                    <span className="th-set-field-label">{t('settings.chunkSizeMB')}</span>
                    <Stepper value={draft.chunkSizeMB} min={4} max={512} onChange={(v) => setDraft({ ...draft, chunkSizeMB: v })} />
                  </div>
                  <div className="th-set-adv-item">
                    <span className="th-set-field-label">{t('settings.maxRetries')}</span>
                    <Stepper value={draft.maxRetries} min={0} max={10} onChange={(v) => setDraft({ ...draft, maxRetries: v })} />
                  </div>
                  <div className="th-set-adv-item">
                    <span className="th-set-field-label">{t('settings.stallTimeoutSec')}</span>
                    <Stepper value={draft.stallTimeoutSec} min={5} max={600} onChange={(v) => setDraft({ ...draft, stallTimeoutSec: v })} />
                  </div>
                </div>
                <div className="th-set-tip">{t('settings.advancedTip')}</div>
              </div>
            </section>
          )}

          {err && (
            <div className="th-alert-error">
              <div className="th-alert-error-msg">{err}</div>
            </div>
          )}
          </div>
        </div>

        <div className="th-modal-footer">
          <button type="button" className="th-btn th-btn-ghost" onClick={onClose} disabled={saving}>{t('btn.cancel')}</button>
          <button type="button" className="th-btn th-btn-primary" onClick={save} disabled={saving}>
            {saving ? t('settings.saving') : t('settings.save')}
          </button>
        </div>
      </div>
    </div>
  );
}
