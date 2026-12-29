import { useState } from 'react';
import { api, type ComposeParseResult, type ImportResult } from '../api';
import { usePrefs } from '../i18n';
import { FolderIcon } from './Icons';
import ModalShell from './ModalShell';

interface SelectedFile {
  path: string;
  name: string;
  content: string;
}

interface Props {
  projectId?: string;
  createNew?: boolean;
  onClose: () => void;
  onImported: (projectId: string, result: ImportResult) => void;
}

export default function ImportComposeModal({ projectId = '', createNew = false, onClose, onImported }: Props) {
  const { t } = usePrefs();
  const [files, setFiles] = useState<SelectedFile[]>([]);
  const [pasteContent, setPasteContent] = useState('');
  const [envContent, setEnvContent] = useState('');
  const [showEnv, setShowEnv] = useState(false);
  const [projectName, setProjectName] = useState('');
  const [preview, setPreview] = useState<ComposeParseResult | null>(null);
  const [conflictMode, setConflictMode] = useState('skip');
  const [parsing, setParsing] = useState(false);
  const [importing, setImporting] = useState(false);
  const [error, setError] = useState('');

  // 已选文件按顺序在前，手动粘贴的 YAML（若有）作为最后一份叠加配置
  const buildContents = (list = files, pasted = pasteContent) => {
    const out = list.map((f) => f.content);
    if (pasted.trim()) out.push(pasted);
    return out;
  };

  const runParse = async (nextFiles = files, nextPasted = pasteContent, envText = envContent) => {
    const contents = buildContents(nextFiles, nextPasted);
    if (contents.length === 0) {
      setPreview(null);
      return;
    }
    setParsing(true);
    setError('');
    try {
      const res = await api.parseCompose(contents, envText, projectId);
      setPreview(res);
      if (createNew && res?.projectName) {
        setProjectName((prev) => prev || res.projectName);
      }
    } catch (e) {
      setPreview(null);
      setError(String(e));
    } finally {
      setParsing(false);
    }
  };

  const chooseFiles = async () => {
    setError('');
    try {
      const selections = await api.chooseComposeFiles();
      if (!selections || selections.length === 0) return;
      const merged = [...files];
      const newEnvs: string[] = [];
      for (const sel of selections) {
        if (!sel || !sel.content) continue;
        const item: SelectedFile = { path: sel.path || sel.fileName, name: sel.fileName || sel.path, content: sel.content };
        const idx = merged.findIndex((f) => f.path === item.path);
        if (idx >= 0) merged[idx] = item;
        else merged.push(item);
        if (sel.envContent && sel.envContent.trim()) newEnvs.push(sel.envContent.trim());
      }
      // 合并新读到的 .env（同名 key 由 parseEnvFile 后面的覆盖前面的）
      const nextEnv = newEnvs.length > 0 ? (envContent.trim() ? envContent.trim() + '\n' : '') + newEnvs.join('\n') : envContent;
      setFiles(merged);
      setEnvContent(nextEnv);
      if (newEnvs.length > 0) setShowEnv(true);
      await runParse(merged, pasteContent, nextEnv);
    } catch (e) {
      setError(String(e));
    }
  };

  const removeFile = (path: string) => {
    const next = files.filter((f) => f.path !== path);
    setFiles(next);
    void runParse(next, pasteContent, envContent);
  };

  const confirmImport = async () => {
    const contents = buildContents();
    if (contents.length === 0) {
      setError(t('proj.import.orPaste'));
      return;
    }
    const fallbackBase = files[0]?.name.replace(/\.(ya?ml)$/i, '') ?? '';
    const effectiveProjectName = projectName.trim() || (preview?.projectName ?? '') || fallbackBase || 'compose-project';
    setImporting(true);
    setError('');
    let createdId = '';
    try {
      let targetId = projectId;
      if (createNew) {
        const created = await api.createProject(effectiveProjectName, '');
        if (!created) throw new Error(t('proj.loadFailed'));
        createdId = created.id;
        targetId = created.id;
      }
      const res = await api.importCompose(targetId, contents, envContent, conflictMode);
      onImported(targetId, res);
      onClose();
    } catch (e) {
      // 新建项目后若导入失败，清理刚创建的空项目避免残留
      if (createdId) {
        try { await api.deleteProject(createdId); } catch { /* ignore */ }
      }
      setError(String(e));
    } finally {
      setImporting(false);
    }
  };

  const hasAnyContent = files.length > 0 || pasteContent.trim().length > 0;

  return (
    <ModalShell
      size="xl"
      title={createNew ? t('proj.importNewTitle') : t('proj.importTitle')}
      onClose={onClose}
      closeDisabled={parsing || importing}
      bodyClassName="th-step-body th-import-body"
      footer={(close) => (
        <>
          <button type="button" className="th-btn th-btn-ghost" onClick={close} disabled={parsing || importing}>
            {t('btn.cancel')}
          </button>
          <button
            type="button"
            className="th-btn th-btn-primary"
            onClick={() => void confirmImport()}
            disabled={parsing || importing || !hasAnyContent}
          >
            {importing ? t('proj.import.importing') : t('proj.import.confirmBtn')}
          </button>
        </>
      )}
    >
      {createNew && (
        <div className="th-field-block">
          <label className="th-field-label">{t('proj.import.projectNameLabel')}</label>
          <input
            className="th-input"
            value={projectName}
            placeholder={t('proj.form.namePlaceholder')}
            onChange={(e) => setProjectName(e.target.value)}
          />
        </div>
      )}

      <div className="th-dir-row th-import-file-row">
        <button type="button" className="th-btn th-btn-ghost" onClick={() => void chooseFiles()} disabled={parsing || importing}>
          <FolderIcon size={15} /> {t('proj.import.fileBtn')}
        </button>
        <span className="th-field-tip">
          {files.length > 0 ? t('proj.import.fileCount', { count: files.length }) : t('proj.import.orPaste')}
        </span>
      </div>

      {files.length > 0 && (
        <div className="th-proj-file-chips">
          {files.map((f, idx) => (
            <span className="th-proj-file-chip" key={f.path} title={f.path}>
              <span className="th-proj-file-idx">{idx + 1}</span>
              <span className="th-proj-file-name">{f.name}</span>
              <button type="button" className="th-proj-file-remove" disabled={parsing || importing} onClick={() => removeFile(f.path)}>
                ×
              </button>
            </span>
          ))}
        </div>
      )}

      {files.length > 1 && (
        <div className="th-field-tip th-import-merge-tip">{t('proj.import.mergeTip')}</div>
      )}

      <textarea
        className="th-ref-area th-mono-area"
        rows={files.length > 0 ? 4 : 7}
        value={pasteContent}
        placeholder={t('proj.import.placeholder')}
        onChange={(e) => { setPasteContent(e.target.value); if (error) setError(''); }}
      />

      <div className="th-import-parse-row">
        <button type="button" className="th-link-btn" onClick={() => setShowEnv((v) => !v)}>
          {showEnv ? '▾' : '▸'} {t('proj.import.envToggle')}
        </button>
        <button
          type="button"
          className="th-btn th-btn-ghost"
          onClick={() => void runParse()}
          disabled={parsing || !hasAnyContent}
        >
          {parsing ? t('proj.import.parsing') : t('proj.import.parseBtn')}
        </button>
      </div>
      {showEnv && (
        <textarea
          className="th-ref-area th-mono-area th-env-area"
          rows={3}
          value={envContent}
          placeholder="TAG=latest&#10;REGISTRY=docker.io"
          onChange={(e) => setEnvContent(e.target.value)}
        />
      )}

      {preview && (
        <div className="th-field-block">
          <div className="th-field-label">{t('proj.import.previewTitle', { count: preview.services?.length ?? 0 })}</div>
          <div className="th-proj-preview-list">
            {(preview.services ?? []).map((s) => (
              <div className="th-proj-preview-row" key={s.name}>
                <strong>{s.name}</strong>
                <span className="mono" title={s.image}>{s.image}</span>
                {s.conflict && <em className="th-proj-conflict-tag">{t('proj.import.conflictBadge')}</em>}
                {s.extra && Object.keys(s.extra).length > 0 && (
                  <em className="th-plat-tag" title={Object.keys(s.extra).join(', ')}>{Object.keys(s.extra).length} fields</em>
                )}
              </div>
            ))}
          </div>
          {preview.warnings && preview.warnings.length > 0 && (
            <div className="th-proj-warning-box">
              <div className="th-proj-warning-title">{t('proj.import.warnings')}（{preview.warnings.length}）</div>
              {preview.warnings.map((w, i) => <div key={i} className="th-proj-warning-item">· {w}</div>)}
            </div>
          )}
        </div>
      )}

      {!createNew && (
        <div className="th-field-block">
          <div className="th-field-label">{t('proj.import.conflictLabel')}</div>
          <div className="th-import-radio-row">
            {[
              ['skip', t('proj.import.conflictSkip')],
              ['overwrite', t('proj.import.conflictOverwrite')],
              ['rename', t('proj.import.conflictRename')],
            ].map(([val, label]) => (
              <label key={val} className="th-proj-radio">
                <input type="radio" name="conflictMode" checked={conflictMode === val} onChange={() => setConflictMode(val)} />
                {label}
              </label>
            ))}
          </div>
        </div>
      )}

      {error && <div className="th-alert-error"><div className="th-alert-error-msg">{error}</div></div>}
    </ModalShell>
  );
}
