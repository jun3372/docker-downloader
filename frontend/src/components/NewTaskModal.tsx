import { useEffect, useState } from 'react';
import { api, type ImageInspectResult, type PlatformInfo } from '../api';
import { usePrefs } from '../i18n';
import { defaultBundleTarFileName } from '../utils';
import { CheckIcon, CloseIcon, FolderIcon } from './Icons';

interface Props {
  initialOutputDir: string;
  onClose: () => void;
  onCreated: (count: number, savedDir: string) => void;
}

const EXAMPLES = ['nginx:alpine', 'alpine:latest', 'redis:7', 'nginx:1.27'];

type Step = 1 | 2 | 3;

interface ImageItem {
  ref: string;
  platforms: PlatformInfo[];
  selected: string[];
  defaultPlatform: string;
  usedMirror: string;
  error: string;
  querying: boolean;
}

// parseImageRefs 按行解析镜像地址，忽略空行与 # 注释，去重保序；同一行用空格/逗号分隔也一并拆开。
export function parseImageRefs(input: string): string[] {
  const out: string[] = [];
  const seen = new Set<string>();
  for (const rawLine of input.split('\n')) {
    const line = rawLine.trim();
    if (!line || line.startsWith('#')) continue;
    for (const tok of line.split(/[\s,;]+/)) {
      const t = tok.trim();
      if (t && !t.startsWith('#') && !seen.has(t)) {
        seen.add(t);
        out.push(t);
      }
    }
  }
  return out;
}

function inspectResultToItem(ref: string, res: ImageInspectResult | null, prevSelected?: string[]): ImageItem {
  if (!res || !res.platforms || res.platforms.length === 0) {
    return { ref, platforms: [], selected: [], defaultPlatform: '', usedMirror: '', error: '', querying: false };
  }
  const valid = res.platforms.map((p) => p.platform);
  const def = res.defaultPlatform || valid[0] || '';
  const kept = (prevSelected ?? []).filter((p) => valid.includes(p));
  const nextSel = prevSelected ? (kept.length > 0 ? kept : (def ? [def] : valid.slice(0, 1))) : (def ? [def] : valid.slice(0, 1));
  return {
    ref,
    platforms: res.platforms,
    selected: nextSel,
    defaultPlatform: def || valid[0],
    usedMirror: res.usedMirror || '',
    error: '',
    querying: false,
  };
}

export default function NewTaskModal({ initialOutputDir, onClose, onCreated }: Props) {
  const { t } = usePrefs();
  const [step, setStep] = useState<Step>(1);
  const [imageRef, setImageRef] = useState('');
  const [items, setItems] = useState<ImageItem[]>([]);
  const [outputDir, setOutputDir] = useState(initialOutputDir);
  const [fileName, setFileName] = useState('');
  const [fileNameDirty, setFileNameDirty] = useState(false);
  const [loading, setLoading] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  const stepTitles = [t('newtask.step1'), t('newtask.step2'), t('newtask.step3')];

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !loading && !submitting) onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose, loading, submitting]);

  const specsPayload = () => items.map((it) => ({ ref: it.ref, platforms: it.selected }));

  const defaultNameFor = (list: ImageItem[]) =>
    defaultBundleTarFileName(list.map((it) => ({ ref: it.ref, platforms: it.selected })));

  // 查询单个镜像平台（失败返回带 error 的占位项，不阻断其它镜像）
  const fetchOneItem = async (ref: string, prevSelected?: string[]): Promise<ImageItem> => {
    try {
      const res = await api.inspectImage(ref);
      if (!res || !res.platforms || res.platforms.length === 0) {
        throw new Error(t('newtask.errNoPlats'));
      }
      return inspectResultToItem(ref, res, prevSelected);
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      return {
        ref,
        platforms: [],
        selected: [],
        defaultPlatform: '',
        usedMirror: '',
        error: msg || t('newtask.errInspect'),
        querying: false,
      };
    }
  };

  // 只有点击「下一步」才触发查询，输入过程绝不自动拉取架构；多个镜像并发查询
  const queryAndNext = async () => {
    const refs = parseImageRefs(imageRef);
    if (refs.length === 0) {
      setError(t('newtask.errEmpty'));
      return;
    }
    setLoading(true);
    setError('');
    try {
      const results = await Promise.all(refs.map((r) => fetchOneItem(r)));
      setItems(results);
      if (!fileNameDirty || !fileName.trim()) {
        setFileName(defaultNameFor(results));
      }
      setStep(2);
    } finally {
      setLoading(false);
    }
  };

  const retryItem = async (idx: number) => {
    const target = items[idx];
    if (!target || target.querying) return;
    setItems((prev) => prev.map((it, i) => (i === idx ? { ...it, querying: true, error: '' } : it)));
    const fresh = await fetchOneItem(target.ref, target.selected);
    // 若重新查询仍失败，保留原 selected（若此前有）避免误清空
    if (fresh.error && target.selected.length > 0 && target.platforms.length > 0) {
      fresh.platforms = target.platforms;
      fresh.selected = target.selected;
    }
    const next = items.map((it, i) => (i === idx ? fresh : it));
    setItems(next);
    if (!fileNameDirty) setFileName(defaultNameFor(next));
    setError('');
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

  const goStep3 = () => {
    if (items.length === 0) {
      setError(t('newtask.errEmpty'));
      return;
    }
    for (const it of items) {
      if (it.querying || (it.platforms.length === 0 && it.error)) {
        setError(t('newtask.errImgQuery', { ref: it.ref }));
        return;
      }
      if (it.selected.length === 0) {
        setError(t('newtask.errImgNoPlat', { ref: it.ref }));
        return;
      }
    }
    if (!fileNameDirty || !fileName.trim()) {
      setFileName(defaultNameFor(items));
    }
    setError('');
    setStep(3);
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
        // 选择了文件：同时更改下载目录和要保存的文件名称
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
    if (!fileName.trim()) {
      setError(t('newtask.errNoFileName'));
      return;
    }
    if (!outputDir.trim()) {
      setError(t('newtask.errNoDir'));
      return;
    }
    setSubmitting(true);
    setError('');
    try {
      await api.createBundleTask(specsPayload(), outputDir.trim(), fileName.trim());
      onCreated(1, outputDir.trim());
      onClose();
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      setError(msg || t('newtask.errCreate'));
    } finally {
      setSubmitting(false);
    }
  };

  const addExample = (ex: string) => {
    const cur = imageRef.trimEnd();
    setImageRef(cur ? `${cur}\n${ex}` : ex);
    setError('');
  };

  const totalSelected = items.reduce((acc, it) => acc + it.selected.length, 0);

  return (
    <div className="th-modal-mask" onClick={() => !loading && !submitting && onClose()}>
      <div className="th-modal th-newtask-modal" onClick={(e) => e.stopPropagation()}>
        <div className="th-modal-header">
          <div className="th-modal-title">{t('newtask.title')}</div>
          <button type="button" className="th-modal-close" onClick={onClose} disabled={loading || submitting} title={t('btn.cancel')}>
            <CloseIcon size={16} />
          </button>
        </div>

        {/* 步骤指示条：只能点击回退已到达的步骤 */}
        <div className="th-steps">
          {stepTitles.map((title, idx) => {
            const s = (idx + 1) as Step;
            const state = s === step ? 'active' : s < step ? 'done' : 'todo';
            return (
              <div className="th-step-wrap" key={title}>
                <button
                  type="button"
                  className={`th-step ${state}`}
                  disabled={s > step || loading || submitting}
                  onClick={() => { setError(''); setStep(s); }}
                >
                  <span className="th-step-num">
                    {s < step ? <CheckIcon size={12} /> : s}
                  </span>
                  <span>{title}</span>
                </button>
                {idx < stepTitles.length - 1 && <span className={`th-step-line ${s < step ? 'done' : ''}`} />}
              </div>
            );
          })}
        </div>

        <div className="th-modal-body th-step-body">
          {step === 1 && (
            <div className="th-step-panel">
              <textarea
                className={`th-ref-area ${error ? 'has-error' : ''}`}
                rows={5}
                value={imageRef}
                autoFocus
                onChange={(e) => { setImageRef(e.target.value); if (error) setError(''); }}
                onKeyDown={(e) => {
                  if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                    e.preventDefault();
                    void queryAndNext();
                  }
                }}
                placeholder={t('newtask.placeholderMulti')}
              />
              <div className="th-example-row">
                <span>{t('newtask.examples')}</span>
                {EXAMPLES.map((ex) => (
                  <button
                    key={ex}
                    type="button"
                    className="th-chip"
                    onClick={() => addExample(ex)}
                  >
                    + {ex}
                  </button>
                ))}
              </div>
              <div className="th-step-hint">{t('newtask.step1HintMulti')}</div>
            </div>
          )}

          {step === 2 && (
            <div className="th-step-panel">
              <div className="th-img-groups-scroll">
                {items.map((it, idx) => {
                  const allSelected = it.platforms.length > 0 && it.selected.length === it.platforms.length;
                  return (
                    <div className="th-img-group-card" key={it.ref}>
                      <div className="th-img-group-head">
                        <label className="th-img-group-title">
                          <input
                            type="checkbox"
                            checked={allSelected}
                            disabled={it.platforms.length === 0}
                            onChange={() => toggleAllFor(idx)}
                          />
                          <strong title={it.ref}>{it.ref}</strong>
                        </label>
                        <div className="th-img-group-actions">
                          {it.usedMirror && !it.error && <span className="th-list-muted">{it.usedMirror}</span>}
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
                                <input
                                  type="checkbox"
                                  checked={checked}
                                  onChange={() => togglePlatform(idx, p.platform)}
                                />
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
                <span>{items.length > 1 ? t('newtask.bundleHint', { count: items.length }) : t('newtask.mergeHint')}</span>
                <span className="th-list-count">{t('newtask.selectedCount', { count: totalSelected })}</span>
              </div>
            </div>
          )}

          {step === 3 && (
            <div className="th-step-panel">
              <div className="th-confirm-summary">
                <div className="th-summary-line">
                  <span className="th-summary-label">{t('newtask.imageLabel')}</span>
                  <span className="th-summary-img-count">{t('newtask.imagesCountLabel', { count: items.length })}</span>
                </div>
                {items.map((it) => (
                  <div className="th-summary-img-item" key={it.ref}>
                    <strong className="mono">{it.ref}</strong>
                    <div className="th-summary-plats">
                      {it.selected.map((p) => <em key={p} className="th-plat-tag">{p}</em>)}
                    </div>
                  </div>
                ))}
              </div>

              <div className="th-field-block">
                <div className="th-field-label">{t('newtask.dirLabel')}</div>
                <div className="th-dir-row">
                  <div className="th-dir-capsule" title={outputDir}>
                    <span className="th-dir-folder"><FolderIcon size={17} /></span>
                    <span>{outputDir}</span>
                  </div>
                  <div style={{ display: 'flex', gap: 8, flexShrink: 0 }}>
                    <button type="button" className="th-btn th-btn-ghost" onClick={chooseFile}>
                      {t('newtask.chooseLocalFile')}
                    </button>
                    <button type="button" className="th-btn th-btn-ghost" onClick={chooseDir}>
                      {t('newtask.chooseLocalDir')}
                    </button>
                  </div>
                </div>
              </div>

              <div className="th-field-block">
                <label className="th-field-label" htmlFor="tar-file-name">{t('newtask.fileNameLabel')}</label>
                <input
                  id="tar-file-name"
                  className="th-input th-filename-input"
                  value={fileName}
                  onChange={(e) => { setFileName(e.target.value); setFileNameDirty(true); if (error) setError(''); }}
                  placeholder="images_bundle.tar"
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      void submit();
                    }
                  }}
                />
                <div className="th-field-tip">{t('newtask.fileNameTipMulti')}</div>
              </div>
            </div>
          )}

          {error && (
            <div className="th-alert-error">
              <div className="th-alert-error-title">{t('newtask.errTitle')}</div>
              <div className="th-alert-error-msg">{error}</div>
              <div className="th-alert-error-tip">{t('newtask.errTip')}</div>
            </div>
          )}
        </div>

        <div className="th-modal-footer th-modal-footer-between">
          <div className="th-newtask-actions">
            <button type="button" className="th-btn th-btn-ghost" onClick={onClose} disabled={loading || submitting}>
              {t('btn.cancel')}
            </button>
            {step > 1 && (
              <button
                type="button"
                className="th-btn th-btn-ghost"
                onClick={() => { setError(''); setStep((step - 1) as Step); }}
                disabled={loading || submitting}
              >
                {t('newtask.back')}
              </button>
            )}
          </div>
          <div className="th-newtask-actions">
            {step === 1 && (
              <button
                type="button"
                className="th-btn th-btn-primary th-btn-lg"
                onClick={() => void queryAndNext()}
                disabled={loading || submitting}
              >
                {loading ? t('newtask.querying') : t('newtask.next')}
              </button>
            )}
            {step === 2 && (
              <button type="button" className="th-btn th-btn-primary th-btn-lg" onClick={goStep3} disabled={loading}>
                {t('newtask.next')}
              </button>
            )}
            {step === 3 && (
              <button type="button" className="th-btn th-btn-primary th-btn-lg" onClick={() => void submit()} disabled={submitting}>
                {submitting ? t('newtask.submitting') : t('newtask.submit')}
              </button>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
