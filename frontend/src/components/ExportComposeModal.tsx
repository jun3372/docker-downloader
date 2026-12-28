import { useEffect, useState } from 'react';
import { api } from '../api';
import { usePrefs } from '../i18n';
import { copyText } from '../utils';
import { CloseIcon } from './Icons';

interface Props {
  projectId: string;
  projectName: string;
  onClose: () => void;
  onToast: (text: string, kind?: 'info' | 'error') => void;
}

function safeYamlName(name: string): string {
  const s = name.trim().replace(/[\\/:*?"<>|\s]+/g, '-');
  return `${s || 'docker-compose'}.yml`;
}

export default function ExportComposeModal({ projectId, projectName, onClose, onToast }: Props) {
  const { t } = usePrefs();
  const [yaml, setYaml] = useState('');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    let cancelled = false;
    api.exportCompose(projectId)
      .then((text) => { if (!cancelled) setYaml(text || ''); })
      .catch((e) => { if (!cancelled) setError(String(e)); })
      .finally(() => { if (!cancelled) setLoading(false); });
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') onClose(); };
    window.addEventListener('keydown', onKey);
    return () => {
      cancelled = true;
      window.removeEventListener('keydown', onKey);
    };
  }, [projectId, onClose]);

  const handleCopy = async () => {
    await copyText(yaml);
    onToast(t('toast.copied'));
  };

  const handleSave = async () => {
    setSaving(true);
    setError('');
    try {
      const path = await api.saveComposeFile(safeYamlName(projectName), yaml);
      if (path) onToast(t('proj.export.savedToast', { path }));
    } catch (e) {
      setError(String(e));
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="th-modal-mask" onClick={onClose}>
      <div className="th-modal th-newtask-modal" onClick={(e) => e.stopPropagation()}>
        <div className="th-modal-header">
          <div className="th-modal-title">{t('proj.exportTitle')} - {projectName}</div>
          <button type="button" className="th-modal-close" onClick={onClose}><CloseIcon size={16} /></button>
        </div>
        <div className="th-modal-body">
          {loading ? (
            <div className="th-step-hint">{t('newtask.querying')}</div>
          ) : (
            <pre className="th-proj-yaml-preview">{yaml}</pre>
          )}
          {error && <div className="th-alert-error"><div className="th-alert-error-msg">{error}</div></div>}
        </div>
        <div className="th-modal-footer">
          <button type="button" className="th-btn th-btn-ghost" onClick={onClose}>{t('btn.cancel')}</button>
          <button type="button" className="th-btn th-btn-ghost" onClick={() => void handleCopy()} disabled={!yaml}>{t('btn.copy')}</button>
          <button type="button" className="th-btn th-btn-primary" onClick={() => void handleSave()} disabled={!yaml || saving}>
            {t('proj.export.saveFile')}
          </button>
        </div>
      </div>
    </div>
  );
}
