import { useEffect, useState } from 'react';
import { api, type Project } from '../api';
import { usePrefs } from '../i18n';
import { CloseIcon } from './Icons';

interface Props {
  initial?: Project | null;
  onClose: () => void;
  onSaved: (project: Project | null) => void;
}

export default function ProjectFormModal({ initial, onClose, onSaved }: Props) {
  const { t } = usePrefs();
  const [name, setName] = useState(initial?.name ?? '');
  const [description, setDescription] = useState(initial?.description ?? '');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !submitting) onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose, submitting]);

  const submit = async () => {
    if (!name.trim()) {
      setError(t('proj.form.nameLabel'));
      return;
    }
    setSubmitting(true);
    setError('');
    try {
      if (initial) {
        await api.updateProject(initial.id, name.trim(), description.trim());
        onSaved(null);
      } else {
        const created = await api.createProject(name.trim(), description.trim());
        onSaved(created);
      }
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
          <div className="th-modal-title">{initial ? t('proj.editTitle') : t('proj.createTitle')}</div>
          <button type="button" className="th-modal-close" onClick={onClose} disabled={submitting} title={t('btn.cancel')}>
            <CloseIcon size={16} />
          </button>
        </div>
        <div className="th-modal-body">
          <div className="th-field-block">
            <label className="th-field-label">{t('proj.form.nameLabel')}</label>
            <input
              className="th-input"
              style={{ width: '100%' }}
              value={name}
              autoFocus
              placeholder={t('proj.form.namePlaceholder')}
              onChange={(e) => { setName(e.target.value); if (error) setError(''); }}
              onKeyDown={(e) => { if (e.key === 'Enter') void submit(); }}
            />
          </div>
          <div className="th-field-block">
            <label className="th-field-label">{t('proj.form.descLabel')}</label>
            <input
              className="th-input"
              style={{ width: '100%' }}
              value={description}
              placeholder={t('proj.form.descPlaceholder')}
              onChange={(e) => setDescription(e.target.value)}
              onKeyDown={(e) => { if (e.key === 'Enter') void submit(); }}
            />
          </div>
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
