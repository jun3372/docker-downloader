import { useState } from 'react';
import { api, type Project } from '../api';
import { usePrefs } from '../i18n';
import ModalShell from './ModalShell';

interface Props {
  initial?: Project | null;
  onClose: () => void;
  onSaved: (project: Project | null) => void;
}

const FORM_ID = 'proj-form';

export default function ProjectFormModal({ initial, onClose, onSaved }: Props) {
  const { t } = usePrefs();
  const [name, setName] = useState(initial?.name ?? '');
  const [description, setDescription] = useState(initial?.description ?? '');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  const submit = async () => {
    if (!name.trim()) {
      setError(t('proj.form.nameRequired'));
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

  const nameInvalid = !!error && !name.trim();

  return (
    <ModalShell
      size="md"
      title={initial ? t('proj.editTitle') : t('proj.createTitle')}
      onClose={onClose}
      closeDisabled={submitting}
      bodyClassName="th-form-body"
      footer={(close) => (
        <>
          <button type="button" className="th-btn th-btn-ghost" onClick={close} disabled={submitting}>
            {t('btn.cancel')}
          </button>
          <button type="submit" form={FORM_ID} className="th-btn th-btn-primary" disabled={submitting}>
            {t('btn.confirm')}
          </button>
        </>
      )}
    >
      <form id={FORM_ID} className="th-form-inner" onSubmit={(e) => { e.preventDefault(); void submit(); }}>
        <div className="th-field-block">
          <label className="th-field-label" htmlFor="proj-form-name">{t('proj.form.nameLabel')}</label>
          <input
            id="proj-form-name"
            className={`th-input${nameInvalid ? ' th-input-invalid' : ''}`}
            value={name}
            autoFocus
            maxLength={60}
            placeholder={t('proj.form.namePlaceholder')}
            onChange={(e) => { setName(e.target.value); if (error) setError(''); }}
          />
        </div>
        <div className="th-field-block">
          <label className="th-field-label" htmlFor="proj-form-desc">{t('proj.form.descLabel')}</label>
          <textarea
            id="proj-form-desc"
            className="th-input th-textarea"
            rows={3}
            maxLength={300}
            value={description}
            placeholder={t('proj.form.descPlaceholder')}
            onChange={(e) => setDescription(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                void submit();
              }
            }}
          />
          <div className="th-field-tip">{t('proj.form.descTip')}</div>
        </div>
        {error && <div className="th-alert-error"><div className="th-alert-error-msg">{error}</div></div>}
      </form>
    </ModalShell>
  );
}
