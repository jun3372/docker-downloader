import { useEffect, useState } from 'react';
import { api, type Service } from '../api';
import { usePrefs } from '../i18n';
import { CloseIcon } from './Icons';

interface Props {
  projectId: string;
  initial?: Service | null;
  onClose: () => void;
  onSaved: () => void;
}

export default function ServiceFormModal({ projectId, initial, onClose, onSaved }: Props) {
  const { t } = usePrefs();
  const [name, setName] = useState(initial?.name ?? '');
  const [image, setImage] = useState(initial?.image ?? '');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  const extraKeys = initial?.extra ? Object.keys(initial.extra) : [];

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !submitting) onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose, submitting]);

  const submit = async () => {
    if (!name.trim() || !image.trim()) {
      setError(!name.trim() ? t('proj.svcForm.nameLabel') : t('proj.svcForm.imageLabel'));
      return;
    }
    setSubmitting(true);
    setError('');
    try {
      if (initial) {
        await api.updateService(initial.id, { name: name.trim(), image: image.trim(), extra: initial.extra ?? null });
      } else {
        await api.createService(projectId, { name: name.trim(), image: image.trim(), extra: null });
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
              value={image}
              placeholder={t('proj.svcForm.imagePlaceholder')}
              onChange={(e) => { setImage(e.target.value); if (error) setError(''); }}
              onKeyDown={(e) => { if (e.key === 'Enter') void submit(); }}
            />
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
  );
}
