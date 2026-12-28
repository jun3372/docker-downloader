import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api, type Project, type Service } from '../api';
import { usePrefs } from '../i18n';
import { formatDateTime } from '../utils';
import ImportComposeModal from './ImportComposeModal';
import ExportComposeModal from './ExportComposeModal';
import ProjectDownloadModal from './ProjectDownloadModal';
import ProjectFormModal from './ProjectFormModal';
import ServiceFormModal from './ServiceFormModal';
import WindowControls, { needsCustomWindowControls } from './WindowControls';
import {
  BackIcon,
  CloseIcon,
  DownloadTrayIcon,
  EditIcon,
  LayersIcon,
  SearchIcon,
  TrashIcon,
} from './Icons';

interface Props {
  initialOutputDir: string;
  onToast: (text: string, kind?: 'info' | 'error') => void;
  onCreatedTasks: (count: number, dir: string) => void;
}

export default function ProjectsView({ initialOutputDir, onToast, onCreatedTasks }: Props) {
  const { t } = usePrefs();
  const [projects, setProjects] = useState<Project[]>([]);
  const [loadingList, setLoadingList] = useState(true);
  const [keyword, setKeyword] = useState('');
  const [activeProjectId, setActiveProjectId] = useState<string | null>(null);
  const [detail, setDetail] = useState<Project | null>(null);
  const [loadingDetail, setLoadingDetail] = useState(false);
  const [checkedIds, setCheckedIds] = useState<string[]>([]);
  const checkAllRef = useRef<HTMLInputElement | null>(null);

  const [showProjectForm, setShowProjectForm] = useState(false);
  const [editingProject, setEditingProject] = useState<Project | null>(null);
  const [showServiceForm, setShowServiceForm] = useState(false);
  const [editingService, setEditingService] = useState<Service | null>(null);
  const [showImportCurrent, setShowImportCurrent] = useState(false);
  const [showImportNew, setShowImportNew] = useState(false);
  const [exportTarget, setExportTarget] = useState<{ id: string; name: string } | null>(null);
  const [downloadTargets, setDownloadTargets] = useState<Service[] | null>(null);
  const [confirmDeleteProject, setConfirmDeleteProject] = useState<Project | null>(null);
  const [confirmDeleteService, setConfirmDeleteService] = useState<Service | null>(null);
  const [deleting, setDeleting] = useState(false);

  const refreshList = useCallback(async () => {
    try {
      const list = await api.listProjects();
      setProjects(list ?? []);
    } catch (e) {
      onToast(String(e), 'error');
    } finally {
      setLoadingList(false);
    }
  }, [onToast]);

  useEffect(() => {
    void refreshList();
  }, [refreshList]);

  const refreshDetail = useCallback(async (selectAll = false) => {
    if (!activeProjectId) return;
    setLoadingDetail(true);
    try {
      const p = await api.getProject(activeProjectId);
      if (!p) {
        setActiveProjectId(null);
        setDetail(null);
        void refreshList();
        return;
      }
      const svcs = p.services ?? [];
      setDetail({ ...p, services: svcs });
      setCheckedIds((prev) => {
        if (selectAll) return svcs.map((s) => s.id);
        const valid = new Set(svcs.map((s) => s.id));
        return prev.filter((id) => valid.has(id));
      });
    } catch (e) {
      onToast(t('proj.loadFailed') + ': ' + String(e), 'error');
      setActiveProjectId(null);
      setDetail(null);
    } finally {
      setLoadingDetail(false);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeProjectId, onToast]);

  useEffect(() => {
    if (activeProjectId) {
      void refreshDetail(false);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeProjectId]);

  const openProject = (id: string) => {
    setDetail(null);
    setCheckedIds([]);
    setActiveProjectId(id);
  };

  const backToList = () => {
    setActiveProjectId(null);
    setDetail(null);
    setCheckedIds([]);
    void refreshList();
  };

  const filteredProjects = useMemo(() => {
    const kw = keyword.trim().toLowerCase();
    if (!kw) return projects;
    return projects.filter((p) => p.name.toLowerCase().includes(kw) || (p.description || '').toLowerCase().includes(kw));
  }, [projects, keyword]);

  const services = useMemo(() => detail?.services ?? [], [detail]);
  const checkedSet = useMemo(() => new Set(checkedIds), [checkedIds]);
  const allChecked = services.length > 0 && checkedIds.length === services.length;
  const someChecked = checkedIds.length > 0 && !allChecked;

  useEffect(() => {
    if (checkAllRef.current) checkAllRef.current.indeterminate = someChecked;
  }, [someChecked]);

  const toggleCheckAll = () => {
    setCheckedIds(allChecked ? [] : services.map((s) => s.id));
  };

  const toggleOne = (id: string) => {
    setCheckedIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  };

  const doDeleteProject = async () => {
    if (!confirmDeleteProject) return;
    setDeleting(true);
    try {
      await api.deleteProject(confirmDeleteProject.id);
      setConfirmDeleteProject(null);
      if (activeProjectId === confirmDeleteProject.id) backToList();
      else await refreshList();
    } catch (e) {
      onToast(String(e), 'error');
    } finally {
      setDeleting(false);
    }
  };

  const doDeleteService = async () => {
    if (!confirmDeleteService) return;
    setDeleting(true);
    try {
      await api.deleteService(confirmDeleteService.id);
      setConfirmDeleteService(null);
      await refreshDetail(false);
    } catch (e) {
      onToast(String(e), 'error');
    } finally {
      setDeleting(false);
    }
  };

  const selectedServices = useMemo(
    () => services.filter((s) => checkedSet.has(s.id)),
    [services, checkedSet],
  );

  const headerRow = (
    <div className="th-tabs-row">
      <div className="th-proj-breadcrumb">
        {activeProjectId ? (
          <>
            <button type="button" className="th-pill-btn" onClick={backToList}>
              <BackIcon size={14} />{t('proj.backList')}
            </button>
            <span className="th-proj-crumb-title">{detail?.name || t('proj.title')}</span>
          </>
        ) : (
          <span className="th-proj-crumb-title"><LayersIcon size={20} />{t('proj.title')}</span>
        )}
      </div>
      <div className="th-tabs-right">
        {needsCustomWindowControls() && <WindowControls />}
      </div>
    </div>
  );

  return (
    <>
      {headerRow}
      {activeProjectId ? (
        <div className="th-proj-page" onContextMenu={(e) => e.preventDefault()}>
          <div className="th-proj-detail-head">
            <div className="th-proj-detail-info">
              <div className="th-proj-detail-name">{detail?.name}</div>
              {detail?.description && <div className="th-proj-detail-desc">{detail.description}</div>}
            </div>
            <div className="th-proj-detail-actions">
              <button type="button" className="th-btn th-btn-ghost" onClick={() => setShowImportCurrent(true)}>{t('proj.import')}</button>
              <button type="button" className="th-btn th-btn-ghost" disabled={!detail} onClick={() => detail && setExportTarget({ id: detail.id, name: detail.name })}>
                {t('proj.export')}
              </button>
              <button type="button" className="th-btn th-btn-ghost" disabled={!detail} onClick={() => { if (detail) { setEditingProject(detail); setShowProjectForm(true); } }}>
                {t('proj.edit')}
              </button>
              {detail && (
                <button type="button" className="th-btn th-btn-ghost th-btn-danger-text" onClick={() => setConfirmDeleteProject(detail)}>
                  {t('proj.delete')}
                </button>
              )}
            </div>
          </div>

          <div className="th-action-row" style={{ marginTop: 0 }}>
            <div className="th-proj-select-info">
              <input ref={checkAllRef} type="checkbox" checked={allChecked} disabled={services.length === 0} onChange={toggleCheckAll} />
              <span>{t('proj.selectedInfo', { selected: selectedServices.length, total: services.length })}</span>
              <button type="button" className="th-link-btn" disabled={services.length === 0} onClick={() => setCheckedIds(services.map((s) => s.id))}>
                {t('proj.selectAll')}
              </button>
              {checkedIds.length > 0 && (
                <button type="button" className="th-link-btn" onClick={() => setCheckedIds([])}>{t('proj.clearSelection')}</button>
              )}
            </div>
            <div className="th-pill-group">
              <button type="button" className="th-pill-btn" onClick={() => { setEditingService(null); setShowServiceForm(true); }}>
                ＋ {t('proj.addService')}
              </button>
              <button
                type="button"
                className="th-btn th-btn-primary"
                disabled={selectedServices.length === 0}
                onClick={() => setDownloadTargets(selectedServices)}
              >
                <DownloadTrayIcon size={15} />{t('proj.downloadSelected', { count: selectedServices.length })}
              </button>
              <button
                type="button"
                className="th-btn th-btn-ghost"
                disabled={services.length === 0}
                onClick={() => { setCheckedIds(services.map((s) => s.id)); setDownloadTargets(services); }}
              >
                {t('proj.downloadAll')}
              </button>
            </div>
          </div>

          <div className="th-proj-svc-wrap">
            {loadingDetail && services.length === 0 ? (
              <div className="th-step-hint" style={{ padding: 24 }}>{t('newtask.querying')}</div>
            ) : services.length === 0 ? (
              <div className="th-empty">
                <div className="th-empty-icon"><LayersIcon size={40} /></div>
                <div className="th-empty-sub">{t('proj.svcEmpty')}</div>
                <button type="button" className="th-btn th-btn-primary th-empty-btn" onClick={() => { setEditingService(null); setShowServiceForm(true); }}>
                  ＋ {t('proj.addService')}
                </button>
              </div>
            ) : (
              <table className="th-proj-table">
                <thead>
                  <tr>
                    <th style={{ width: 40 }}></th>
                    <th style={{ width: '18%' }}>{t('proj.svcNameCol')}</th>
                    <th>{t('proj.imageCol')}</th>
                    <th style={{ width: 170 }}>{t('proj.extraCol')}</th>
                    <th style={{ width: 96 }}>{t('proj.actionsCol')}</th>
                  </tr>
                </thead>
                <tbody>
                  {services.map((s) => {
                    const extraKeys = s.extra ? Object.keys(s.extra) : [];
                    return (
                      <tr key={s.id} className={checkedSet.has(s.id) ? 'checked' : ''} onClick={() => toggleOne(s.id)}>
                        <td onClick={(e) => e.stopPropagation()}>
                          <input type="checkbox" checked={checkedSet.has(s.id)} onChange={() => toggleOne(s.id)} />
                        </td>
                        <td><strong>{s.name}</strong></td>
                        <td className="mono th-proj-img-cell" title={s.image}>{s.image}</td>
                        <td>
                          {extraKeys.length > 0 ? (
                            <span className="th-plat-tag" title={extraKeys.join(', ')}>
                              {extraKeys.length} · {extraKeys.slice(0, 2).join(', ')}
                            </span>
                          ) : (
                            <span className="th-list-muted">-</span>
                          )}
                        </td>
                        <td onClick={(e) => e.stopPropagation()}>
                          <div style={{ display: 'flex', gap: 6 }}>
                            <button type="button" className="th-icon-btn" title={t('proj.svcEditTitle')} onClick={() => { setEditingService(s); setShowServiceForm(true); }}>
                              <EditIcon size={14} />
                            </button>
                            <button type="button" className="th-icon-btn th-icon-danger" title={t('proj.delete')} onClick={() => setConfirmDeleteService(s)}>
                              <TrashIcon size={14} />
                            </button>
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            )}
          </div>
        </div>
      ) : (
        <div className="th-proj-page" onContextMenu={(e) => e.preventDefault()}>
          <div className="th-action-row" style={{ marginTop: 0 }}>
            <div className="th-search-wrap th-proj-search" style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
              <SearchIcon size={15} />
              <input
                className="th-search-input"
                style={{ opacity: 1, width: 240 }}
                value={keyword}
                placeholder={t('proj.searchPlaceholder')}
                onChange={(e) => setKeyword(e.target.value)}
              />
            </div>
            <div className="th-pill-group">
              <button type="button" className="th-btn th-btn-ghost" onClick={() => setShowImportNew(true)}>{t('proj.importNew')}</button>
              <button type="button" className="th-btn th-btn-primary" onClick={() => { setEditingProject(null); setShowProjectForm(true); }}>
                ＋ {t('proj.new')}
              </button>
            </div>
          </div>

          {loadingList ? (
            <div className="th-step-hint" style={{ padding: 24 }}>{t('newtask.querying')}</div>
          ) : filteredProjects.length === 0 ? (
            <div className="th-empty">
              <div className="th-empty-icon"><LayersIcon size={40} /></div>
              <div className="th-empty-title">{t('proj.emptyTitle')}</div>
              <div className="th-empty-sub">{keyword ? '' : t('proj.emptySub')}</div>
              {!keyword && (
                <div style={{ display: 'flex', gap: 10, marginTop: 14 }}>
                  <button type="button" className="th-btn th-btn-ghost" onClick={() => setShowImportNew(true)}>{t('proj.importNew')}</button>
                  <button type="button" className="th-btn th-btn-primary" onClick={() => { setEditingProject(null); setShowProjectForm(true); }}>
                    ＋ {t('proj.new')}
                  </button>
                </div>
              )}
            </div>
          ) : (
            <div className="th-proj-grid">
              {filteredProjects.map((p) => (
                <div className="th-proj-card" key={p.id} onClick={() => openProject(p.id)}>
                  <div className="th-proj-card-head">
                    <div className="th-proj-card-icon"><LayersIcon size={20} /></div>
                    <div style={{ flex: 1, minWidth: 0 }}>
                      <div className="th-proj-card-name" title={p.name}>{p.name}</div>
                      <div className="th-proj-card-meta">{t('proj.serviceCount', { count: p.serviceCount })} · {formatDateTime(p.updatedAt)}</div>
                    </div>
                  </div>
                  <div className="th-proj-card-desc" title={p.description}>{p.description || '-'}</div>
                  <div className="th-proj-card-foot" onClick={(e) => e.stopPropagation()}>
                    <button type="button" className="th-btn th-btn-primary th-btn-sm" onClick={() => openProject(p.id)}>{t('proj.enter')}</button>
                    <div style={{ display: 'flex', gap: 4 }}>
                      <button type="button" className="th-icon-btn" title={t('proj.export')} onClick={() => setExportTarget({ id: p.id, name: p.name })}>
                        <DownloadTrayIcon size={14} />
                      </button>
                      <button type="button" className="th-icon-btn" title={t('proj.edit')} onClick={() => { setEditingProject(p); setShowProjectForm(true); }}>
                        <EditIcon size={14} />
                      </button>
                      <button type="button" className="th-icon-btn th-icon-danger" title={t('proj.delete')} onClick={() => setConfirmDeleteProject(p)}>
                        <TrashIcon size={14} />
                      </button>
                    </div>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      {showProjectForm && (
        <ProjectFormModal
          initial={editingProject}
          onClose={() => setShowProjectForm(false)}
          onSaved={(created) => {
            void refreshList();
            if (activeProjectId) void refreshDetail(false);
            if (created && !activeProjectId) {
              // 新建项目后直接进入详情，方便立即添加/导入服务
              openProject(created.id);
            }
          }}
        />
      )}

      {showServiceForm && detail && (
        <ServiceFormModal
          projectId={detail.id}
          initial={editingService}
          onClose={() => setShowServiceForm(false)}
          onSaved={() => {
            void refreshDetail(false);
            void refreshList();
          }}
        />
      )}

      {showImportCurrent && detail && (
        <ImportComposeModal
          projectId={detail.id}
          onClose={() => setShowImportCurrent(false)}
          onImported={(_pid, res) => {
            onToast(t('proj.import.resultToast', { added: res.added, updated: res.updated, skipped: res.skipped }));
            void refreshDetail(false);
            void refreshList();
          }}
        />
      )}

      {showImportNew && (
        <ImportComposeModal
          createNew
          onClose={() => setShowImportNew(false)}
          onImported={(pid, res) => {
            onToast(t('proj.import.resultToast', { added: res.added, updated: res.updated, skipped: res.skipped }));
            void refreshList();
            openProject(pid);
          }}
        />
      )}

      {exportTarget && (
        <ExportComposeModal
          projectId={exportTarget.id}
          projectName={exportTarget.name}
          onClose={() => setExportTarget(null)}
          onToast={onToast}
        />
      )}

      {downloadTargets && downloadTargets.length > 0 && (
        <ProjectDownloadModal
          projectName={detail?.name ?? ''}
          services={downloadTargets}
          initialOutputDir={initialOutputDir}
          onClose={() => setDownloadTargets(null)}
          onCreated={onCreatedTasks}
        />
      )}

      {(confirmDeleteProject || confirmDeleteService) && (
        <div className="th-modal-mask" onClick={() => !deleting && (setConfirmDeleteProject(null), setConfirmDeleteService(null))}>
          <div className="th-modal th-confirm-modal" onClick={(e) => e.stopPropagation()}>
            <div className="th-modal-header">
              <div className="th-modal-title">
                {confirmDeleteProject
                  ? t('proj.deleteConfirmTitle', { name: confirmDeleteProject.name })
                  : t('proj.deleteServiceConfirmTitle', { name: confirmDeleteService?.name ?? '' })}
              </div>
              <button type="button" className="th-modal-close" disabled={deleting} onClick={() => { setConfirmDeleteProject(null); setConfirmDeleteService(null); }}>
                <CloseIcon size={16} />
              </button>
            </div>
            <div className="th-modal-body">
              <p className="th-confirm-desc">{confirmDeleteProject ? t('proj.deleteConfirmTip') : t('proj.deleteServiceConfirmTip')}</p>
            </div>
            <div className="th-modal-footer">
              <button type="button" className="th-btn th-btn-ghost" disabled={deleting} onClick={() => { setConfirmDeleteProject(null); setConfirmDeleteService(null); }}>
                {t('btn.cancel')}
              </button>
              <button type="button" className="th-btn th-btn-primary" disabled={deleting} onClick={() => void (confirmDeleteProject ? doDeleteProject() : doDeleteService())}>
                {t('btn.confirm')}
              </button>
            </div>
          </div>
        </div>
      )}
    </>
  );
}
