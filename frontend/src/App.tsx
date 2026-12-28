import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api, onProgress, type Settings, type Snapshot, type TaskInfo } from './api';
import { LOCALES, usePrefs } from './i18n';
import SettingsModal, { type SettingsTab } from './components/SettingsModal';
import NewTaskModal from './components/NewTaskModal';
import ProjectsView from './components/ProjectsView';
import TaskContextMenu, { type ContextMenuItem } from './components/TaskContextMenu';
import TaskDetailModal from './components/TaskDetailModal';
import WindowControls, { needsCustomWindowControls } from './components/WindowControls';
import {
  baseName,
  copyText,
  formatBytes,
  formatBytesCompact,
  formatDateTime,
  formatSpeed,
  getCreateSwitchPref,
  isActiveStatus,
  isDownloadingCategory,
  statusKey,
} from './utils';

type Category = 'downloading' | 'completed' | 'trash' | 'history';
type FilterStatus = 'all' | 'active' | 'paused' | 'error' | 'completed' | 'canceled';

interface Toast {
  id: number;
  text: string;
  kind: 'info' | 'error';
}

interface ContextMenuState {
  taskId: string;
  x: number;
  y: number;
}

interface ConfirmState {
  ids: string[];
  action: 'delete' | 'clearTrash';
}

const FILTER_OPTIONS: FilterStatus[] = ['all', 'active', 'paused', 'error', 'completed', 'canceled'];

import {
  BroomIcon,
  CheckCircleIcon,
  CheckIcon,
  CloseIcon,
  DownloadTrayIcon,
  FileIcon,
  FilterIcon,
  FolderIcon,
  GearIcon,
  HistoryIcon,
  LangIcon,
  LayersIcon,
  MoonIcon,
  PauseIcon,
  PlayIcon,
  SearchIcon,
  SortIcon,
  SunIcon,
  TrashIcon,
  UndoIcon,
  WhaleLogo,
} from './components/Icons';

export default function App() {
  const { t, locale, setLocale, setTheme, resolvedTheme } = usePrefs();
  const [snap, setSnap] = useState<Snapshot | null>(null);
  const [tasks, setTasks] = useState<TaskInfo[]>([]);
  const [category, setCategory] = useState<Category>('downloading');
  const [view, setView] = useState<'downloads' | 'projects'>('downloads');
  const [filterStatus, setFilterStatus] = useState<FilterStatus>('all');
  const [filterMenuOpen, setFilterMenuOpen] = useState(false);
  const [keyword, setKeyword] = useState('');
  const [searchOpen, setSearchOpen] = useState(false);
  const [sortDesc, setSortDesc] = useState<boolean>(() => {
    try { return localStorage.getItem('app.sortDesc') !== 'false'; } catch { return true; }
  });
  const [outputDir, setOutputDir] = useState('');
  const [settings, setSettings] = useState<Settings | null>(null);
  const [showSettings, setShowSettings] = useState(false);
  const [settingsTab, setSettingsTab] = useState<SettingsTab>('general');
  const [showNewTask, setShowNewTask] = useState(false);
  const [showLangMenu, setShowLangMenu] = useState(false);
  const [toasts, setToasts] = useState<Toast[]>([]);
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [ctxMenu, setCtxMenu] = useState<ContextMenuState | null>(null);
  const [detailTaskId, setDetailTaskId] = useState<string | null>(null);
  const [confirmState, setConfirmState] = useState<ConfirmState | null>(null);
  const [deleteFiles, setDeleteFiles] = useState(false);
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [renameValue, setRenameValue] = useState('');
  const renameDoneRef = useRef<string | null>(null);

  const pushToast = useCallback((text: string, kind: 'info' | 'error' = 'info') => {
    const id = Date.now() + Math.random();
    setToasts((prev) => [...prev, { id, text, kind }]);
    setTimeout(() => {
      setToasts((prev) => prev.filter((x) => x.id !== id));
    }, 3600);
  }, []);

  const applySnapshot = useCallback((s: Snapshot) => {
    setSnap(s);
    setTasks(s.tasks || []);
  }, []);

  useEffect(() => {
    api.getSettings().then((s) => {
      setSettings(s);
      setOutputDir(s.defaultOutputDir || '');
    }).catch((e) => pushToast(t('toast.loadSettingsFailed', { err: String(e) }), 'error'));

    api.getTasks().then((list) => {
      if (list) setTasks(list);
    }).catch(() => {});

    const off = onProgress(applySnapshot);
    const timer = setInterval(() => {
      api.getTasks().then((list) => {
        if (list) setTasks(list);
      }).catch(() => {});
    }, 2000);

    return () => {
      off();
      clearInterval(timer);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [applySnapshot, pushToast]);

  const handleAction = async (fn: () => Promise<unknown>): Promise<boolean> => {
    try {
      await fn();
      return true;
    } catch (e) {
      pushToast(String(e), 'error');
      return false;
    }
  };

  const openSettings = (tab: SettingsTab) => {
    setSettingsTab(tab);
    setShowSettings(true);
  };

  const toggleSort = () => {
    const next = !sortDesc;
    setSortDesc(next);
    try { localStorage.setItem('app.sortDesc', next ? 'true' : 'false'); } catch { /* ignore */ }
  };

  const switchCategory = (next: Category) => {
    setView('downloads');
    setCategory(next);
    setFilterStatus('all');
    setFilterMenuOpen(false);
    setSelectedIds([]);
    setCtxMenu(null);
    setRenamingId(null);
  };

  const selectedSet = useMemo(() => new Set(selectedIds), [selectedIds]);
  const validSelectedIds = useMemo(
    () => selectedIds.filter((id) => tasks.some((x) => x.id === id)),
    [selectedIds, tasks],
  );

  const nonTrashTasks = useMemo(() => tasks.filter((x) => x.trashedAt === 0), [tasks]);
  const downloadingCount = useMemo(() => nonTrashTasks.filter((x) => isDownloadingCategory(x.status)).length, [nonTrashTasks]);
  const completedCount = useMemo(() => nonTrashTasks.filter((x) => x.status === 'completed').length, [nonTrashTasks]);
  const trashCount = useMemo(() => tasks.length - nonTrashTasks.length, [tasks, nonTrashTasks]);

  const filteredTasks = useMemo(() => {
    const list = tasks.filter((x) => {
      const trashed = x.trashedAt > 0;
      if (category === 'trash') {
        if (!trashed) return false;
      } else {
        if (trashed) return false;
        if (category === 'downloading' && !isDownloadingCategory(x.status)) return false;
        if (category === 'completed' && x.status !== 'completed') return false;
        if (filterStatus !== 'all') {
          if (filterStatus === 'active') {
            if (!isActiveStatus(x.status)) return false;
          } else if (x.status !== filterStatus) {
            return false;
          }
        }
      }
      if (keyword.trim()) {
        const kw = keyword.toLowerCase();
        return (
          x.displayName.toLowerCase().includes(kw) ||
          (x.platforms || []).some((pl) => pl.toLowerCase().includes(kw)) ||
          x.repo.toLowerCase().includes(kw) ||
          (x.filePath || '').toLowerCase().includes(kw)
        );
      }
      return true;
    });
    return list.sort((a, b) => (sortDesc ? b.createdAt - a.createdAt : a.createdAt - b.createdAt));
  }, [tasks, category, filterStatus, keyword, sortDesc]);

  const filteredIdsKey = filteredTasks.map((x) => x.id).join(',');
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'a') {
        const tag = (document.activeElement as HTMLElement | null)?.tagName;
        if (tag === 'INPUT' || tag === 'TEXTAREA') return;
        if (showNewTask || showSettings || confirmState || detailTaskId) return;
        e.preventDefault();
        setSelectedIds(filteredIdsKey ? filteredIdsKey.split(',') : []);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [filteredIdsKey, showNewTask, showSettings, confirmState, detailTaskId]);

  const totalSpeed = snap?.totalSpeedBps ?? nonTrashTasks.reduce((acc, x) => acc + (x.speedBps || 0), 0);
  const activeWorkers = snap?.activeWorkers ?? 0;
  const maxWorkers = snap?.maxWorkers ?? settings?.workerPoolSize ?? 8;

  const handleCopy = async (text: string) => {
    try {
      await copyText(text);
      pushToast(t('toast.copied'));
    } catch (e) {
      pushToast(String(e), 'error');
    }
  };

  const handleMoveToTrash = async (ids: string[]) => {
    if (ids.length === 0) return;
    const ok = await handleAction(async () => {
      await Promise.all(ids.map((id) => api.moveToTrash(id)));
    });
    if (ok) {
      setSelectedIds((prev) => prev.filter((id) => !ids.includes(id)));
      pushToast(t('toast.movedToTrash'));
    }
  };

  const handleRestore = async (ids: string[]) => {
    if (ids.length === 0) return;
    const ok = await handleAction(async () => {
      await Promise.all(ids.map((id) => api.restoreFromTrash(id)));
    });
    if (ok) {
      setSelectedIds((prev) => prev.filter((id) => !ids.includes(id)));
      pushToast(t('toast.restored'));
    }
  };

  const handleRedownload = async (x: TaskInfo) => {
    const ok = await handleAction(() =>
      api.createBundleTask(
        (x.images && x.images.length > 0)
          ? x.images.map((im) => ({ ref: im.ref, platforms: im.platforms }))
          : (x.refInput || '').split('\n').map((r) => r.trim()).filter(Boolean).map((r) => ({ ref: r, platforms: x.platforms ?? [] })),
        x.outputDir,
        baseName(x.filePath),
      ),
    );
    if (ok) {
      if (getCreateSwitchPref()) switchCategory('downloading');
      pushToast(t('toast.reDownload'));
    }
  };

  const handleMoveFile = async (x: TaskInfo) => {
    await handleAction(async () => {
      const dir = await api.chooseDirectory();
      if (!dir) return;
      await api.moveTaskFile(x.id, dir);
      pushToast(t('toast.movedFile'));
    });
  };

  const handleClearInvalid = async () => {
    try {
      const n = await api.clearInvalidTasks();
      pushToast(n > 0 ? t('toast.clearedInvalid', { count: n }) : t('toast.noInvalid'));
      setSelectedIds([]);
    } catch (e) {
      pushToast(String(e), 'error');
    }
  };

  const startRename = (x: TaskInfo) => {
    renameDoneRef.current = null;
    setRenamingId(x.id);
    setRenameValue(baseName(x.filePath) || `${x.displayName}.tar`);
  };

  const commitRename = (x: TaskInfo) => {
    if (renamingId !== x.id || renameDoneRef.current === x.id) return;
    renameDoneRef.current = x.id;
    setRenamingId(null);
    const val = renameValue.trim();
    if (val && val !== baseName(x.filePath)) {
      void handleAction(() => api.renameTask(x.id, val)).then((ok) => {
        if (ok) pushToast(t('toast.renamed'));
      });
    }
  };

  const cancelRename = (id: string) => {
    renameDoneRef.current = id;
    setRenamingId(null);
  };

  const handleConfirmAction = async () => {
    if (!confirmState) return;
    if (confirmState.action === 'clearTrash') {
      const ok = await handleAction(() => api.clearTrash());
      if (ok) {
        pushToast(t('toast.trashCleared'));
        setSelectedIds([]);
        setConfirmState(null);
      }
      return;
    }
    const ids = confirmState.ids;
    const ok = await handleAction(async () => {
      for (const id of ids) {
        await api.removeTask(id, deleteFiles);
      }
    });
    if (ok) {
      setSelectedIds((prev) => prev.filter((id) => !ids.includes(id)));
      setConfirmState(null);
      setDeleteFiles(false);
    }
  };

  const handleRowClick = (e: React.MouseEvent, id: string) => {
    if ((e.target as HTMLElement).closest('button, input')) return;
    setFilterMenuOpen(false);
    if (e.metaKey || e.ctrlKey) {
      setSelectedIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
    } else {
      setSelectedIds([id]);
    }
  };

  const handleRowContextMenu = (e: React.MouseEvent, x: TaskInfo) => {
    e.preventDefault();
    e.stopPropagation();
    if (!selectedSet.has(x.id)) {
      setSelectedIds([x.id]);
    }
    setFilterMenuOpen(false);
    setCtxMenu({ taskId: x.id, x: e.clientX, y: e.clientY });
  };

  const buildContextMenuItems = (): ContextMenuItem[] => {
    if (!ctxMenu) return [];
    const menuTask = tasks.find((x) => x.id === ctxMenu.taskId);
    if (!menuTask) return [];
    const targetIds = selectedSet.has(menuTask.id) && validSelectedIds.length > 0
      ? validSelectedIds
      : [menuTask.id];
    const selectAll = () => setSelectedIds(filteredTasks.map((x) => x.id));
    const revealLabel = snap?.hostOS && snap.hostOS !== 'darwin' ? t('ctx.openDir') : t('ctx.revealFinder');

    if (menuTask.trashedAt > 0) {
      return [
        { key: 'restore', label: t('ctx.restore'), onClick: () => void handleRestore(targetIds) },
        {
          key: 'delete',
          label: t('ctx.deleteForever'),
          danger: true,
          onClick: () => { setDeleteFiles(false); setConfirmState({ ids: targetIds, action: 'delete' }); },
        },
        { key: 'selectAll', label: t('ctx.selectAll'), sepBefore: true, onClick: selectAll },
        { key: 'reveal', label: revealLabel, onClick: () => void handleAction(() => api.openFileLocation(menuTask.filePath)) },
        { key: 'detail', label: t('ctx.detail'), sepBefore: true, onClick: () => setDetailTaskId(menuTask.id) },
      ];
    }

    return [
      {
        key: 'open',
        label: t('ctx.openFile'),
        disabled: menuTask.status !== 'completed',
        onClick: () => void handleAction(() => api.openFile(menuTask.filePath)),
      },
      { key: 'reveal', label: revealLabel, onClick: () => void handleAction(() => api.openFileLocation(menuTask.filePath)) },
      { key: 'trash', label: t('ctx.moveToTrash'), sepBefore: true, onClick: () => void handleMoveToTrash(targetIds) },
      {
        key: 'delete',
        label: t('ctx.deleteForever'),
        danger: true,
        onClick: () => { setDeleteFiles(false); setConfirmState({ ids: targetIds, action: 'delete' }); },
      },
      { key: 'rename', label: t('ctx.rename'), disabled: targetIds.length > 1, onClick: () => startRename(menuTask) },
      { key: 'selectAll', label: t('ctx.selectAll'), sepBefore: true, onClick: selectAll },
      { key: 'redownload', label: t('ctx.redownload'), onClick: () => void handleRedownload(menuTask) },
      { key: 'moveDir', label: t('ctx.moveToDir'), sepBefore: true, onClick: () => void handleMoveFile(menuTask) },
      { key: 'detail', label: t('ctx.detail'), sepBefore: true, onClick: () => setDetailTaskId(menuTask.id) },
    ];
  };

  const detailTask = detailTaskId ? tasks.find((x) => x.id === detailTaskId) ?? null : null;

  return (
    <div className="th-app">
      <aside className="th-sidebar">
        <div className="th-brand">
          <div className="th-brand-logo"><WhaleLogo size={64} /></div>
        </div>

        <nav className="th-nav">
          <button className={`th-nav-item ${view === 'downloads' && category === 'downloading' ? 'active' : ''}`} onClick={() => switchCategory('downloading')}>
            <span className="th-nav-left"><DownloadTrayIcon />{t('nav.download')}</span>
            <span className="th-badge">{downloadingCount}</span>
          </button>
          <button className={`th-nav-item ${view === 'downloads' && category === 'completed' ? 'active' : ''}`} onClick={() => switchCategory('completed')}>
            <span className="th-nav-left"><CheckCircleIcon />{t('nav.completed')}</span>
          </button>
          <button className={`th-nav-item ${view === 'downloads' && category === 'history' ? 'active' : ''}`} onClick={() => switchCategory('history')}>
            <span className="th-nav-left"><HistoryIcon />{t('tab.history')}</span>
          </button>
          <button className={`th-nav-item ${view === 'projects' ? 'active' : ''}`} onClick={() => setView('projects')}>
            <span className="th-nav-left"><LayersIcon />{t('nav.projects')}</span>
          </button>
        </nav>

        <div className="th-side-bottom">
          <button className="th-side-circle" title={t('tip.lang')} onClick={() => setShowLangMenu((v) => !v)}>
            <LangIcon />
          </button>
          <button
            className="th-side-circle"
            title={t('tip.theme')}
            onClick={() => setTheme(resolvedTheme === 'dark' ? 'light' : 'dark')}
          >
            {resolvedTheme === 'dark' ? <SunIcon /> : <MoonIcon />}
          </button>
          <button className="th-side-circle" title={t('tip.settings')} onClick={() => openSettings('general')}>
            <GearIcon />
          </button>
        </div>

        {showLangMenu && (
          <>
            <div style={{ position: 'fixed', inset: 0, zIndex: 50 }} onClick={() => setShowLangMenu(false)} />
            <div className="th-lang-pop" style={{ zIndex: 51 }}>
              {LOCALES.map((l) => (
                <button
                  key={l.value}
                  type="button"
                  className={`th-lang-opt ${locale === l.value ? 'active' : ''}`}
                  onClick={() => { setLocale(l.value); setShowLangMenu(false); }}
                >
                  <span>{l.label}</span>
                  {locale === l.value && <CheckIcon size={14} />}
                </button>
              ))}
            </div>
          </>
        )}
      </aside>

      <div className="th-main">
        {view === 'downloads' ? (
          <>
          <div className="th-tabs-row">
            <div className="th-tabs">
              <button className={`th-tab ${category === 'downloading' ? 'active' : ''}`} onClick={() => switchCategory('downloading')}>
                {t('tab.downloading')}<span className="th-tab-count">{downloadingCount}</span>
              </button>
              <button className={`th-tab ${category === 'completed' ? 'active' : ''}`} onClick={() => switchCategory('completed')}>
                {t('tab.completed')}<span className="th-tab-count">{completedCount}</span>
              </button>
              <button className={`th-tab ${category === 'trash' ? 'active' : ''}`} onClick={() => switchCategory('trash')}>
                {t('tab.trash')}
              </button>
              <button className={`th-tab ${category === 'history' ? 'active' : ''}`} onClick={() => switchCategory('history')}>
                {t('tab.history')}
              </button>
            </div>
            <div className="th-tabs-right">
              <div className="th-search-wrap">
                {searchOpen && (
                  <input
                    className="th-search-input"
                    value={keyword}
                    autoFocus
                    onChange={(e) => setKeyword(e.target.value)}
                    onBlur={() => { if (!keyword) setSearchOpen(false); }}
                    placeholder={t('action.searchPlaceholder')}
                  />
                )}
              </div>
              <button className="th-circle-ring" title={t('action.searchPlaceholder')} onClick={() => setSearchOpen((v) => !v)}>
                <SearchIcon />
              </button>
              <button className="th-circle-add" title={t('newtask.title')} onClick={() => setShowNewTask(true)}>+</button>
              {needsCustomWindowControls() && <WindowControls />}
            </div>
          </div>

          <div className="th-action-row">
            <div className="th-group-title">
              {validSelectedIds.length > 0 ? t('selected.count', { count: validSelectedIds.length }) : ''}
            </div>
            <div className="th-pill-group">
              {category === 'downloading' && (
                <>
                  <button className="th-pill-btn" onClick={() => handleAction(api.resumeAll)}><PlayIcon />{t('action.allStart')}</button>
                  <button className="th-pill-btn" onClick={() => handleAction(api.pauseAll)}><PauseIcon />{t('action.allPause')}</button>
                </>
              )}
              {category !== 'trash' ? (
                <>
                  <div className="th-filter-wrap">
                    <button
                      className={`th-pill-btn ${filterStatus !== 'all' ? 'filter-active' : ''}`}
                      onClick={() => setFilterMenuOpen((v) => !v)}
                    >
                      <FilterIcon />{t(`filter.${filterStatus}`)}
                    </button>
                    {filterMenuOpen && (
                      <>
                        <div className="th-menu-backdrop" onClick={() => setFilterMenuOpen(false)} />
                        <div className="th-filter-menu">
                          {FILTER_OPTIONS.map((opt) => (
                            <button
                              key={opt}
                              type="button"
                              className={`th-filter-opt ${filterStatus === opt ? 'active' : ''}`}
                              onClick={() => { setFilterStatus(opt); setFilterMenuOpen(false); }}
                            >
                              <span>{t(`filter.${opt}`)}</span>
                              {filterStatus === opt && <CheckIcon size={13} />}
                            </button>
                          ))}
                        </div>
                      </>
                    )}
                  </div>
                  <button
                    className="th-pill-btn"
                    onClick={toggleSort}
                    title={t(sortDesc ? 'action.sortNewestFirst' : 'action.sortOldestFirst')}
                  >
                    <SortIcon />{t('action.sortTime')}
                  </button>
                  <button className="th-pill-btn" onClick={() => void handleClearInvalid()}>
                    <BroomIcon />{t('action.clearInvalid')}
                  </button>
                </>
              ) : (
                <button
                  className="th-pill-btn"
                  disabled={trashCount === 0}
                  onClick={() => { setDeleteFiles(false); setConfirmState({ ids: [], action: 'clearTrash' }); }}
                >
                  <TrashIcon />{t('action.clearTrash')}
                </button>
              )}
            </div>
          </div>

          <div
            className="th-table-wrap"
            onContextMenu={(e) => e.preventDefault()}
            onScroll={() => { if (ctxMenu) setCtxMenu(null); }}
            onClick={(e) => {
              if (!(e.target as HTMLElement).closest('.th-task-item')) setSelectedIds([]);
            }}
          >
            <div className="th-table-head">
              <div>{t('col.name')}</div>
              <div>{t('col.size')}</div>
              <div>{t('col.status')}</div>
            </div>

            {filteredTasks.length === 0 ? (
              <div className="th-empty">
                <div className="th-empty-icon"><WhaleLogo size={40} /></div>
                <div className="th-empty-title">
                  {category === 'trash' ? t('tab.trash') : nonTrashTasks.length === 0 ? t('empty.title') : t('empty.filteredTitle')}
                </div>
                {category !== 'trash' && <div className="th-empty-sub">{t('empty.sub')}</div>}
                {category !== 'trash' && (
                  <button className="th-btn th-btn-primary th-empty-btn" onClick={() => setShowNewTask(true)}>＋ {t('empty.createBtn')}</button>
                )}
              </div>
            ) : (
              filteredTasks.map((x) => {
                const running = isActiveStatus(x.status);
                const canResume = x.status === 'paused' || x.status === 'error' || x.status === 'canceled';
                const trashed = x.trashedAt > 0;
                const plats = x.platforms ?? [];
                const barClass = x.status === 'paused' ? 'paused' : '';
                const fileName = baseName(x.filePath);
                const subText = x.totalLayers > 0
                  ? `(${t('task.layers', { count: x.totalLayers })}${plats.length > 1 ? ` · ${t('task.mergePlats', { count: plats.length })}` : ''})`
                  : plats.length > 1
                    ? `(${t('task.mergePlats', { count: plats.length })})`
                    : t('task.savedFile');
                return (
                  <div
                    className={`th-task-item ${selectedSet.has(x.id) ? 'selected' : ''}`}
                    key={x.id}
                    onClick={(e) => handleRowClick(e, x.id)}
                    onContextMenu={(e) => handleRowContextMenu(e, x)}
                  >
                    <div className="th-task-row">
                      <div className="th-name-cell" onDoubleClick={() => { if (x.status === 'completed') void handleAction(() => api.openFile(x.filePath)); }}>
                        <div className="th-task-icon"><WhaleLogo size={25} /></div>
                        <div className="th-task-text">
                          <div className="th-task-title" title={x.refInput}>{x.displayName}</div>
                          {renamingId === x.id ? (
                            <input
                              className="th-rename-input"
                              value={renameValue}
                              autoFocus
                              onFocus={(e) => e.currentTarget.select()}
                              onClick={(e) => e.stopPropagation()}
                              onMouseDown={(e) => e.stopPropagation()}
                              onChange={(e) => setRenameValue(e.target.value)}
                              onKeyDown={(e) => {
                                if (e.key === 'Enter') {
                                  e.preventDefault();
                                  commitRename(x);
                                } else if (e.key === 'Escape') {
                                  e.preventDefault();
                                  cancelRename(x.id);
                                }
                              }}
                              onBlur={() => commitRename(x)}
                            />
                          ) : (
                            <div className="th-task-sub" title={`${x.filePath}\n${subText}`}>
                              {fileName ? `${fileName}${plats.length > 0 ? ` · ${plats.join(', ')}` : ''}` : subText}
                            </div>
                          )}
                        </div>
                      </div>

                      <div className="th-size-text" title={x.filePath}>
                        {x.status === 'completed'
                          ? formatBytesCompact(x.totalBytes || x.downloadedBytes)
                          : `${formatBytes(x.downloadedBytes)} / ${x.totalBytes > 0 ? formatBytes(x.totalBytes) : t('task.calculating')}${x.totalBytes > 0 ? ` (${x.progress.toFixed(2)}%)` : ''}`}
                      </div>

                      <div className="th-status-cell">
                        {x.status === 'completed' ? (
                          <div className="th-status-inline">
                            <span className="th-finish-time">{formatDateTime(x.finishedAt || x.createdAt)}</span>
                            <span className="th-status-label st-completed">{t('status.completed')}</span>
                          </div>
                        ) : (
                          <>
                            <div className="th-progress-line">
                              <div className={`th-progress-fill ${barClass}`} style={{ width: `${Math.min(100, Math.max(0, x.progress))}%` }} />
                            </div>
                            <div className={`th-status-label st-${x.status}`} title={x.statusText}>
                              {t(statusKey(x.status))}{x.status === 'downloading' && x.speedBps > 0 ? ` · ${formatSpeed(x.speedBps)}` : ''}
                            </div>
                          </>
                        )}
                      </div>

                      <div className="th-row-actions" onClick={(e) => e.stopPropagation()}>
                        {trashed ? (
                          <>
                            <button className="th-icon-btn" title={t('ctx.restore')} onClick={() => void handleRestore([x.id])}><UndoIcon /></button>
                            <span className="th-row-sep" />
                            <button
                              className="th-icon-btn th-icon-danger"
                              title={t('ctx.deleteForever')}
                              onClick={() => { setDeleteFiles(false); setConfirmState({ ids: [x.id], action: 'delete' }); }}
                            >
                              <TrashIcon />
                            </button>
                          </>
                        ) : x.status === 'completed' ? (
                          <>
                            <button className="th-icon-btn" title={t('ctx.openFile')} onClick={() => void handleAction(() => api.openFile(x.filePath))}><FileIcon /></button>
                            <span className="th-row-sep" />
                            <button className="th-icon-btn" title={t('ctx.revealFinder')} onClick={() => handleAction(() => api.openFileLocation(x.filePath))}><FolderIcon /></button>
                            <span className="th-row-sep" />
                            <button className="th-icon-btn th-icon-danger" title={t('ctx.moveToTrash')} onClick={() => void handleMoveToTrash([x.id])}><TrashIcon /></button>
                          </>
                        ) : (
                          <>
                            {running && (
                              <button className="th-icon-btn" title={t('tip.pause')} onClick={() => handleAction(() => api.pauseTask(x.id))}><PauseIcon /></button>
                            )}
                            {canResume && (
                              <button className="th-icon-btn" title={x.status === 'error' ? t('tip.retry') : t('tip.resume')} onClick={() => handleAction(() => api.retryTask(x.id))}><PlayIcon /></button>
                            )}
                            <span className="th-row-sep" />
                            <button className="th-icon-btn th-icon-danger" title={t('ctx.moveToTrash')} onClick={() => void handleMoveToTrash([x.id])}><TrashIcon /></button>
                          </>
                        )}
                      </div>
                    </div>

                    {x.error && (
                      <div className="th-error-block">{t('task.failReason')}{x.error}</div>
                    )}
                  </div>
                );
              })
            )}
          </div>
          </>
        ) : (
          <ProjectsView
            initialOutputDir={(settings?.rememberLastDir !== false ? outputDir : settings?.defaultOutputDir) || ''}
            onToast={pushToast}
            onCreatedTasks={(count, dir) => {
              if (dir && settings && settings.rememberLastDir !== false) setOutputDir(dir);
              pushToast(t('proj.dl.createdToast', { count }));
              if (getCreateSwitchPref()) switchCategory('downloading');
            }}
          />
        )}

        <footer className="th-statusbar">
          <div className="th-status-left">
            <span>{t('statusbar.speed')} <strong>{formatSpeed(totalSpeed)}</strong></span>
          </div>
          <div className="th-status-pills">
            <div className="th-status-pill">{t('statusbar.pool')} {activeWorkers}/{maxWorkers}</div>
            <div className="th-status-pill" title={outputDir}>{t('statusbar.dir')}：{outputDir || '-'}</div>
          </div>
        </footer>
      </div>

      {ctxMenu && (
        <TaskContextMenu
          x={ctxMenu.x}
          y={ctxMenu.y}
          items={buildContextMenuItems()}
          onClose={() => setCtxMenu(null)}
        />
      )}

      {detailTask && (
        <TaskDetailModal
          task={detailTask}
          onCopy={(text) => void handleCopy(text)}
          onClose={() => setDetailTaskId(null)}
        />
      )}

      {confirmState && (
        <div className="th-modal-mask" onClick={() => setConfirmState(null)}>
          <div className="th-modal th-confirm-modal" onClick={(e) => e.stopPropagation()}>
            <div className="th-modal-header">
              <div className="th-modal-title">
                {confirmState.action === 'clearTrash'
                  ? t('confirm.clearTrashTitle')
                  : t('confirm.deleteForeverTitle', { count: confirmState.ids.length })}
              </div>
              <button type="button" className="th-modal-close" onClick={() => setConfirmState(null)} title={t('btn.cancel')}>
                <CloseIcon size={16} />
              </button>
            </div>
            <div className="th-modal-body">
              <p className="th-confirm-desc">{t('confirm.deleteForeverTip')}</p>
              {confirmState.action === 'delete' && (
                <label className="th-check th-confirm-check">
                  <input type="checkbox" checked={deleteFiles} onChange={(e) => setDeleteFiles(e.target.checked)} />
                  {t('confirm.deleteFile')}
                </label>
              )}
            </div>
            <div className="th-modal-footer">
              <button type="button" className="th-btn th-btn-ghost" onClick={() => setConfirmState(null)}>{t('btn.cancel')}</button>
              <button type="button" className="th-btn th-btn-primary" onClick={() => void handleConfirmAction()}>{t('btn.confirm')}</button>
            </div>
          </div>
        </div>
      )}

      {showNewTask && (
        <NewTaskModal
          initialOutputDir={(settings?.rememberLastDir !== false ? outputDir : settings?.defaultOutputDir) || ''}
          onClose={() => setShowNewTask(false)}
          onCreated={(_count, dir) => {
            // 新建任务选择的下载位置仅在本次会话内记住，绝不修改系统默认下载位置 settings.defaultOutputDir
            if (dir && settings && settings.rememberLastDir !== false) {
              setOutputDir(dir);
            }
            if (getCreateSwitchPref()) switchCategory('downloading');
            pushToast(t('toast.taskCreated'));
          }}
        />
      )}

      {showSettings && settings && (
        <SettingsModal
          settings={settings}
          initialTab={settingsTab}
          onClose={() => setShowSettings(false)}
          onSaved={(s) => {
            setSettings(s);
            setOutputDir(s.defaultOutputDir || outputDir);
            pushToast(t('toast.settingsSaved'));
          }}
        />
      )}

      <div className="th-toast-stack">
        {toasts.map((x) => (
          <div key={x.id} className={`th-toast ${x.kind}`}>{x.text}</div>
        ))}
      </div>
    </div>
  );
}
