import { useEffect, useState } from 'react';
import { api, type Service } from '../api';
import { usePrefs } from '../i18n';
import { composeImageRef, splitImageRef } from '../utils';
import { CloseIcon } from './Icons';

interface Props {
  projectId: string;
  initial?: Service | null;
  onClose: () => void;
  onSaved: () => void;
}

interface PasteCandidate {
  raw: string;
  repo: string;
  tag: string;
}

export default function ServiceFormModal({ projectId, initial, onClose, onSaved }: Props) {
  const { t } = usePrefs();
  const initialParts = splitImageRef(initial?.image ?? '');
  const [name, setName] = useState(initial?.name ?? '');
  const [repo, setRepo] = useState(initialParts.repo);
  const [tag, setTag] = useState(initial?.image ? initialParts.tag : '');
  const [pasteCandidate, setPasteCandidate] = useState<PasteCandidate | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  const extraKeys = initial?.extra ? Object.keys(initial.extra) : [];

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (pasteCandidate) {
          setPasteCandidate(null);
          return;
        }
        if (!submitting) onClose();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose, submitting, pasteCandidate]);

  // 仅拦截「粘贴单个完整 地址:tag / digest」的场景；手动输入及带端口的仓库路径（如 localhost:5000/app）不触发
  const onRepoPaste = (e: React.ClipboardEvent<HTMLInputElement>) => {
    const text = (e.clipboardData?.getData('text') || '').trim();
    if (!text || /\s/.test(text)) return;
    const parsed = splitImageRef(text);
    if (!parsed.hasExplicitTag || !parsed.tag) return;
    e.preventDefault();
    setPasteCandidate({ raw: text, repo: parsed.repo, tag: parsed.tag });
  };

  const submit = async () => {
    const image = composeImageRef(repo, tag);
    if (!name.trim() || !image) {
      setError(!name.trim() ? t('proj.svcForm.nameLabel') : t('proj.svcForm.imageLabel'));
      return;
    }
    setSubmitting(true);
    setError('');
    try {
      if (initial) {
        await api.updateService(initial.id, { name: name.trim(), image, extra: initial.extra ?? null });
      } else {
        await api.createService(projectId, { name: name.trim(), image, extra: null });
      }
      onSaved();
      onClose();
    } catch (e) {
      setError(String(e));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <>
      <div className="th-modal-mask" onClick={() => !submitting && onClose()}>
        <div className="th-modal th-confirm-modal" onClick={(e) => e.stopPropagation()}>
          <div className="th-modal-header">
            <div className="th-modal-title">{initial ? t('proj.svcEditTitle') : t('proj.svcCreateTitle')}</div>
            <button type="button" className="th-modal-close" onClick={onClose} disabled={submitting} title={t('btn.cancel')}>
              <CloseIcon size={16} />
            </button>
          </div>
          <div className="th-modal-body">
            <div className="th-field-block">
              <label className="th-field-label">{t('proj.svcForm.nameLabel')}</label>
              <input
                className="th-input"
                style={{ width: '100%' }}
                value={name}
                autoFocus
                placeholder={t('proj.svcForm.namePlaceholder')}
                onChange={(e) => { setName(e.target.value); if (error) setError(''); }}
              />
              <div className="th-field-tip">{t('proj.svcForm.nameTip')}</div>
            </div>
            <div className="th-field-block">
              <label className="th-field-label">{t('proj.svcForm.imageLabel')}</label>
              <input
                className="th-input"
                style={{ width: '100%' }}
                value={repo}
                placeholder="nginx 或 registry.example.com/ns/app"
                onChange={(e) => { setRepo(e.target.value); if (error) setError(''); }}
                onPaste={onRepoPaste}
              />
            </div>
            <div className="th-field-block">
              <label className="th-field-label">{t('proj.svcForm.tagLabel')}</label>
              <input
                className="th-input"
                style={{ width: '100%' }}
                value={tag}
                placeholder={t('proj.svcForm.tagPlaceholder')}
                onChange={(e) => { setTag(e.target.value); if (error) setError(''); }}
                onKeyDown={(e) => { if (e.key === 'Enter') void submit(); }}
              />
              <div className="th-field-tip">{t('proj.svcForm.tagTip')}</div>
            </div>
            {extraKeys.length > 0 && (
              <div className="th-field-tip" style={{ marginBottom: 8 }}>
                {t('proj.svcForm.extraKeep', { count: extraKeys.length, keys: extraKeys.join(', ') })}
              </div>
            )}
            {error && <div className="th-alert-error"><div className="th-alert-error-msg">{error}</div></div>}
          </div>
          <div className="th-modal-footer">
            <button type="button" className="th-btn th-btn-ghost" onClick={onClose} disabled={submitting}>{t('btn.cancel')}</button>
            <button type="button" className="th-btn th-btn-primary" onClick={() => void submit()} disabled={submitting}>
              {t('btn.confirm')}
            </button>
          </div>
        </div>
      </div>

      {pasteCandidate && (
        <div className="th-modal-mask" style={{ zIndex: 1200 }} onClick={() => setPasteCandidate(null)}>
          <div className="th-modal th-confirm-modal" onClick={(e) => e.stopPropagation()}>
            <div className="th-modal-header">
              <div className="th-modal-title">{t('proj.svcForm.pasteSplitTitle')}</div>
              <button type="button" className="th-modal-close" onClick={() => setPasteCandidate(null)}><CloseIcon size={16} /></button>
            </div>
            <div className="th-modal-body">
              <p className="th-confirm-desc" style={{ marginTop: 0 }}>{t('proj.svcForm.pasteSplitDesc', { oldTag: tag || '-' })}</p>
              <div className="th-proj-paste-preview">
                <div className="th-proj-paste-line"><span className="th-field-label">{t('proj.svcForm.imageLabel')}</span><code>{pasteCandidate.repo}</code></div>
                <div className="th-proj-paste-line"><span className="th-field-label">Tag</span><code>{pasteCandidate.tag}</code></div>
              </div>
            </div>
            <div className="th-modal-footer" style={{ flexWrap: 'wrap' }}>
              <button
                type="button"
                className="th-btn th-btn-ghost"
                onClick={() => {
                  setRepo(pasteCandidate.raw);
                  setTag('');
                  setPasteCandidate(null);
                }}
              >
                {t('proj.svcForm.pasteSplitKeep')}
              </button>
              <button
                type="button"
                className="th-btn th-btn-primary"
                autoFocus
                onClick={() => {
                  setRepo(pasteCandidate.repo);
                  setTag(pasteCandidate.tag);
                  setPasteCandidate(null);
                }}
              >
                {t('proj.svcForm.pasteSplitConfirm')}
              </button>
            </div>
          </div>
        </div>
      )}
    </>
  );
}
