import { useEffect, useMemo, useRef, useState } from 'react';
import { api, type ImageSpec, type Service } from '../api';
import { fetchInspectItem, type ImageItem } from '../imageInspect';
import { usePrefs } from '../i18n';
import { defaultBundleTarFileName } from '../utils';
import { CheckIcon, CloseIcon, FolderIcon } from './Icons';

interface Props {
  projectName: string;
  services: Service[];
  initialOutputDir: string;
  onClose: () => void;
  onCreated: (count: number, savedDir: string) => void;
}

type Step = 1 | 2;

export default function ProjectDownloadModal({ projectName, services, initialOutputDir, onClose, onCreated }: Props) {
  const { t } = usePrefs();
  const [step, setStep] = useState<Step>(1);
  const [items, setItems] = useState<ImageItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const [mode, setMode] = useState<'bundle' | 'separate'>('bundle');
  const [outputDir, setOutputDir] = useState(initialOutputDir);
  const [fileName, setFileName] = useState('');
  const [fileNameDirty, setFileNameDirty] = useState(false);
  const startedRef = useRef(false);

  const uniqueImages = useMemo(() => {
    const seen = new Set<string>();
    const out: string[] = [];
    for (const s of services) {
      const ref = s.image.trim();
      if (ref && !seen.has(ref)) {
        seen.add(ref);
        out.push(ref);
      }
    }
    return out;
  }, [services]);

  const defaultNameFor = (list: ImageItem[]) =>
    defaultBundleTarFileName(list.map((it) => ({ ref: it.ref, platforms: it.selected })));

  const loadPlatforms = async () => {
    setLoading(true);
    setError('');
    try {
      const results = await Promise.all(uniqueImages.map((r) => fetchInspectItem(r, t)));
      setItems(results);
      if (!fileNameDirty || !fileName.trim()) setFileName(defaultNameFor(results));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (startedRef.current) return;
    startedRef.current = true;
    void loadPlatforms();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !submitting) onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose, submitting]);

  const retryItem = async (idx: number) => {
    const target = items[idx];
    if (!target || target.querying) return;
    setItems((prev) => prev.map((it, i) => (i === idx ? { ...it, querying: true, error: '' } : it)));
    const fresh = await fetchInspectItem(target.ref, t, target.selected);
    if (fresh.error && target.selected.length > 0 && target.platforms.length > 0) {
      fresh.platforms = target.platforms;
      fresh.selected = target.selected;
    }
    setItems((prev) => prev.map((it, i) => (i === idx ? fresh : it)));
  };

  const togglePlatform = (idx: number, p: string) => {
    setItems((prev) =>
      prev.map((it, i) =>
        i === idx
          ? { ...it, selected: it.selected.includes(p) ? it.selected.filter((x) => x !== p) : [...it.selected, p] }
          : it,
      ),
    );
    if (error) setError('');
  };

  const toggleAllFor = (idx: number) => {
    setItems((prev) =>
      prev.map((it, i) => {
        if (i !== idx) return it;
        const all = it.platforms.length > 0 && it.selected.length === it.platforms.length;
        return { ...it, selected: all ? [] : it.platforms.map((p) => p.platform) };
      }),
    );
    if (error) setError('');
  };

  const goStep2 = () => {
    for (const it of items) {
      if (it.querying || it.error || it.platforms.length === 0) {
        setError(t('newtask.errImgQuery', { ref: it.ref }));
        return;
      }
      if (it.selected.length === 0) {
        setError(t('newtask.errImgNoPlat', { ref: it.ref }));
        return;
      }
    }
    if (!fileNameDirty || !fileName.trim()) setFileName(defaultNameFor(items));
    setError('');
    setStep(2);
  };

  const chooseDir = async () => {
    try {
      const dir = await api.chooseDirectory();
      if (dir) setOutputDir(dir);
    } catch (e) {
      setError(String(e));
    }
  };

  const chooseFile = async () => {
    try {
      const target = await api.chooseTargetFile();
      if (target && target.dir) {
        setOutputDir(target.dir);
        if (target.fileName) {
          setFileName(target.fileName);
          setFileNameDirty(true);
        }
      }
    } catch (e) {
      setError(String(e));
    }
  };

  const submit = async () => {
    if (!outputDir.trim()) {
      setError(t('newtask.errNoDir'));
      return;
    }
    if (mode === 'bundle' && !fileName.trim()) {
      setError(t('newtask.errNoFileName'));
      return;
    }
    setSubmitting(true);
    setError('');
    try {
      const dir = outputDir.trim();
      let count = 0;
      if (mode === 'bundle') {
        const specs: ImageSpec[] = items.map((it) => ({ ref: it.ref, platforms: it.selected }));
        await api.createBundleTask(specs, dir, fileName.trim());
        count = 1;
      } else {
        for (const img of uniqueImages) {
          const it = items.find((x) => x.ref === img);
          const plats = it && it.selected.length > 0 ? it.selected : undefined;
          const created = await api.createTasks(img, plats ?? [], dir, '');
          count += created?.length ?? 1;
        }
      }
      onCreated(count, dir);
      onClose();
    } catch (e) {
      setError(String(e));
    } finally {
      setSubmitting(false);
    }
  };

  const totalSelected = items.reduce((acc, it) => acc + it.selected.length, 0);

  return (
    <div className="th-modal-mask" onClick={() => !submitting && onClose()}>
      <div className="th-modal th-newtask-modal" onClick={(e) => e.stopPropagation()}>
        <div className="th-modal-header">
          <div className="th-modal-title">{t('proj.dl.title')} - {projectName}</div>
          <button type="button" className="th-modal-close" onClick={onClose} disabled={submitting}><CloseIcon size={16} /></button>
        </div>

        <div className="th-steps">
          {[t('proj.dl.step1'), t('proj.dl.step2')].map((title, idx) => {
            const s = (idx + 1) as Step;
            const state = s === step ? 'active' : s < step ? 'done' : 'todo';
            return (
              <div className="th-step-wrap" key={title}>
                <button type="button" className={`th-step ${state}`} disabled={s > step || loading || submitting} onClick={() => { setError(''); setStep(s); }}>
                  <span className="th-step-num">{s < step ? <CheckIcon size={12} /> : s}</span>
                  <span>{title}</span>
                </button>
                {idx === 0 && <span className={`th-step-line ${s < step ? 'done' : ''}`} />}
              </div>
            );
          })}
        </div>

        <div className="th-modal-body th-step-body">
          {step === 1 && (
            <div className="th-step-panel">
              <div className="th-step-hint" style={{ marginBottom: 8 }}>
                {t('proj.dl.selectedSvcs', { count: services.length, imgs: uniqueImages.length })}
              </div>
              {loading ? (
                <div className="th-step-hint">{t('newtask.querying')}</div>
              ) : (
                <>
                  <div className="th-img-groups-scroll">
                    {items.map((it, idx) => {
                      const allSelected = it.platforms.length > 0 && it.selected.length === it.platforms.length;
                      return (
                        <div className="th-img-group-card" key={it.ref}>
                          <div className="th-img-group-head">
                            <label className="th-img-group-title">
                              <input type="checkbox" checked={allSelected} disabled={it.platforms.length === 0} onChange={() => toggleAllFor(idx)} />
                              <strong title={it.ref}>{it.ref}</strong>
                            </label>
                            <div className="th-img-group-actions">
                              <span className="th-list-muted">{t('newtask.selectedCount', { count: it.selected.length })}</span>
                              <button type="button" className="th-link-btn" disabled={it.querying} onClick={() => void retryItem(idx)}>
                                {it.querying ? t('newtask.querying') : t('newtask.reInput')}
                              </button>
                            </div>
                          </div>
                          {it.error && <div className="th-img-group-err">{it.error}</div>}
                          {it.platforms.length > 0 && (
                            <div className="th-img-plat-chips">
                              {it.platforms.map((p) => {
                                const checked = it.selected.includes(p.platform);
                                return (
                                  <label key={p.platform} className={`th-plat-check-chip ${checked ? 'checked' : ''}`}>
                                    <input type="checkbox" checked={checked} onChange={() => togglePlatform(idx, p.platform)} />
                                    <span>{p.platform}</span>
                                  </label>
                                );
                              })}
                            </div>
                          )}
                        </div>
                      );
                    })}
                  </div>
                  <div className="th-list-foot th-multi-foot">
                    <span>{t('newtask.mergeHint')}</span>
                    <span className="th-list-count">{t('newtask.selectedCount', { count: totalSelected })}</span>
                  </div>
                </>
              )}
            </div>
          )}

          {step === 2 && (
            <div className="th-step-panel">
              <div className="th-field-block">
                <div className="th-field-label">{t('proj.dl.modeLabel')}</div>
                <div className="th-proj-mode-options">
                  <label className={`th-proj-mode-card ${mode === 'bundle' ? 'active' : ''}`}>
                    <input type="radio" name="dlMode" checked={mode === 'bundle'} onChange={() => setMode('bundle')} />
                    <div>
                      <strong>{t('proj.dl.modeBundle')}</strong>
                      <div className="th-field-tip">{t('proj.dl.bundleHint')}</div>
                    </div>
                  </label>
                  <label className={`th-proj-mode-card ${mode === 'separate' ? 'active' : ''}`}>
                    <input type="radio" name="dlMode" checked={mode === 'separate'} onChange={() => setMode('separate')} />
                    <div>
                      <strong>{t('proj.dl.modeSeparate')}</strong>
                      <div className="th-field-tip">{t('proj.dl.separateHint')}</div>
                    </div>
                  </label>
                </div>
              </div>

              <div className="th-field-block">
                <div className="th-field-label">{t('newtask.dirLabel')}</div>
                <div className="th-dir-row">
                  <div className="th-dir-capsule" title={outputDir}>
                    <span className="th-dir-folder"><FolderIcon size={17} /></span>
                    <span>{outputDir}</span>
                  </div>
                  <div style={{ display: 'flex', gap: 8, flexShrink: 0 }}>
                    {mode === 'bundle' && (
                      <button type="button" className="th-btn th-btn-ghost" onClick={chooseFile}>{t('newtask.chooseLocalFile')}</button>
                    )}
                    <button type="button" className="th-btn th-btn-ghost" onClick={chooseDir}>{t('newtask.chooseLocalDir')}</button>
                  </div>
                </div>
              </div>

              {mode === 'bundle' && (
                <div className="th-field-block">
                  <label className="th-field-label" htmlFor="proj-dl-filename">{t('newtask.fileNameLabel')}</label>
                  <input
                    id="proj-dl-filename"
                    className="th-input th-filename-input"
                    value={fileName}
                    onChange={(e) => { setFileName(e.target.value); setFileNameDirty(true); if (error) setError(''); }}
                    placeholder="images_bundle.tar"
                  />
                </div>
              )}
            </div>
          )}

          {error && <div className="th-alert-error"><div className="th-alert-error-msg">{error}</div></div>}
        </div>

        <div className="th-modal-footer th-modal-footer-between">
          <div className="th-newtask-actions">
            <button type="button" className="th-btn th-btn-ghost" onClick={onClose} disabled={submitting}>{t('btn.cancel')}</button>
            {step === 2 && (
              <button type="button" className="th-btn th-btn-ghost" onClick={() => { setError(''); setStep(1); }} disabled={submitting}>
                {t('newtask.back')}
              </button>
            )}
          </div>
          <div className="th-newtask-actions">
            {step === 1 ? (
              <button type="button" className="th-btn th-btn-primary th-btn-lg" onClick={goStep2} disabled={loading}>
                {t('newtask.next')}
              </button>
            ) : (
              <button type="button" className="th-btn th-btn-primary th-btn-lg" onClick={() => void submit()} disabled={submitting}>
                {submitting ? t('proj.dl.creating') : t('proj.dl.start')}
              </button>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
