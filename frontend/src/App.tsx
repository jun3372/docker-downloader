import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api, onProgress, type Settings, type Snapshot, type TaskInfo } from './api';
import { usePrefs } from './i18n';
import { useReplayAnimation } from './hooks';
import ModalShell from './components/ModalShell';
import SettingsModal, { type SettingsTab } from './components/SettingsModal';
import NewTaskModal from './components/NewTaskModal';
import ProjectsView from './components/ProjectsView';
import TaskContextMenu, { type ContextMenuItem } from './components/TaskContextMenu';
import TaskDetailModal from './components/TaskDetailModal';
import WindowControls, { needsCustomWindowControls } from './components/WindowControls';
import {
  baseName,
  copyText,
  formatBytesCompact,
  formatDateTime,
  formatDuration,
  formatSpeedParts,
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
  ArrowDownIcon,
  BroomIcon,
  CheckIcon,
  CloseIcon,
  DownloadTrayIcon,
  FileIcon,
  FilterIcon,
  FolderIcon,
  GearIcon,
  InfoIcon,
  LayersIcon,
  MoreIcon,
  PauseLinesIcon,
  SearchIcon,
  SortIcon,
  TarFileIcon,
  TrashIcon,
  UndoIcon,
  WhaleLogo,
} from './components/Icons';

function canResumeStatus(st: string): boolean {
  return st === 'paused' || st === 'error' || st === 'canceled';
}

export default function App() {
  const { t } = usePrefs();
  const [snap, setSnap] = useState<Snapshot | null>(null);
  const [tasks, setTasks] = useState<TaskInfo[]>([]);
  const [category, setCategory] = useState<Category>('downloading');
  const [view, setView] = useState<'downloads' | 'projects'>('downloads');
  const [filterStatus, setFilterStatus] = useState<FilterStatus>('all');
  const [filterMenuOpen, setFilterMenuOpen] = useState(false);
  const [moreMenuOpen, setMoreMenuOpen] = useState(false);
  const [keyword, setKeyword] = useState('');
  const [sortDesc, setSortDesc] = useState<boolean>(() => {
    try { return localStorage.getItem('app.sortDesc') !== 'false'; } catch { return true; }
  });
  const [outputDir, setOutputDir] = useState('');
  const [settings, setSettings] = useState<Settings | null>(null);
  const [showSettings, setShowSettings] = useState(false);
  const [settingsTab, setSettingsTab] = useState<SettingsTab>('general');
  const [showNewTask, setShowNewTask] = useState(false);
  const [toasts, setToasts] = useState<Toast[]>([]);
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [ctxMenu, setCtxMenu] = useState<ContextMenuState | null>(null);
  const [detailTaskId, setDetailTaskId] = useState<string | null>(null);
  const [confirmState, setConfirmState] = useState<ConfirmState | null>(null);
  const [deleteFiles, setDeleteFiles] = useState(false);
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [renameValue, setRenameValue] = useState('');
  const renameDoneRef = useRef<string | null>(null);
  const viewAnimRef = useReplayAnimation<HTMLDivElement>([view]);
  const listAnimRef = useReplayAnimation<HTMLDivElement>([category]);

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

  const closeMenus = () => {
    setFilterMenuOpen(false);
    setMoreMenuOpen(false);
  };

  const switchCategory = (next: Category) => {
    setView('downloads');
    setCategory(next);
    setFilterStatus('all');
    setFilterMenuOpen(false);
    setMoreMenuOpen(false);
    setSelectedIds([]);
    setCtxMenu(null);
    setRenamingId(null);
  };

  const openProjects = () => {
    closeMenus();
    setView('projects');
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
  const speedParts = formatSpeedParts(totalSpeed);
  const globalRunningCount = useMemo(() => nonTrashTasks.filter((x) => isActiveStatus(x.status)).length, [nonTrashTasks]);
  const globalPausedCount = useMemo(() => nonTrashTasks.filter((x) => x.status === 'paused').length, [nonTrashTasks]);
  const globalResumableCount = useMemo(() => nonTrashTasks.filter((x) => canResumeStatus(x.status)).length, [nonTrashTasks]);

  const selectedViewTasks = useMemo(
    () => filteredTasks.filter((x) => selectedSet.has(x.id)),
    [filteredTasks, selectedSet],
  );
  const hasSelection = selectedViewTasks.length > 0;

  const selectedRunningIds = useMemo(
    () => selectedViewTasks.filter((x) => isActiveStatus(x.status)).map((x) => x.id),
    [selectedViewTasks],
  );
  const selectedResumable = useMemo(
    () => selectedViewTasks.filter((x) => canResumeStatus(x.status)),
    [selectedViewTasks],
  );

  const handleBatchPause = async () => {
    if (hasSelection) {
      if (selectedRunningIds.length === 0) return;
      await handleAction(() => Promise.all(selectedRunningIds.map((id) => api.pauseTask(id))));
    } else {
      await handleAction(api.pauseAll);
    }
  };

  const handleBatchStart = async () => {
    if (hasSelection) {
      if (selectedResumable.length === 0) return;
      await handleAction(() =>
        Promise.all(
          selectedResumable.map((x) =>
            x.status === 'paused' ? api.resumeTask(x.id) : api.retryTask(x.id),
          ),
        ),
      );
    } else {
      await handleAction(api.resumeAll);
    }
  };

  const handleOpenSelectedFile = async () => {
    const target = selectedViewTasks.length === 1 ? selectedViewTasks[0] : null;
    if (target && target.status === 'completed') {
      await handleAction(() => api.openFile(target.filePath));
    }
  };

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
    setMoreMenuOpen(false);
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
    setMoreMenuOpen(false);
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
  const revealLabel = snap?.hostOS && snap.hostOS !== 'darwin' ? t('ctx.openDir') : t('ctx.revealFinder');
  const canShowFilterSort = category !== 'trash';

  const renderSummary = () => {
    if (hasSelection) {
      return (
        <div className="th-action-summary">
          <span className="th-summary-selected">{t('selected.count', { count: selectedViewTasks.length })}</span>
          <button type="button" className="th-link-btn" onClick={() => setSelectedIds([])}>
            {t('proj.clearSelection')}
          </button>
        </div>
      );
    }
    if (category === 'downloading' || category === 'history') {
      if (totalSpeed > 0 || globalRunningCount > 0) {
        return (
          <div className="th-action-summary">
            <div className="th-speed-big">
              <span className="th-speed-num">{speedParts.value}</span>
              <span className="th-speed-unit">{speedParts.unit}</span>
            </div>
            {globalRunningCount > 0 && (
              <span className="th-summary-hint">{t('statusbar.activeHint', { count: globalRunningCount })}</span>
            )}
          </div>
        );
      }
      if (globalPausedCount > 0) {
        return (
          <div className="th-action-summary">
            <span className="th-summary-paused">{t('status.paused')}</span>
          </div>
        );
      }
      return (
        <div className="th-action-summary">
          <span className="th-summary-hint">{t('statusbar.emptyHint')}</span>
        </div>
      );
    }
    return (
      <div className="th-action-summary">
        <span className="th-summary-hint">
          {category === 'completed'
            ? `${t('tab.completed')} · ${completedCount}`
            : `${t('tab.trash')} · ${trashCount}`}
        </span>
      </div>
    );
  };

  return (
    <div className={`th-app ${needsCustomWindowControls() ? 'th-frameless' : ''}`}>
      <aside className="th-sidebar">
        <div className="th-brand" title={t('app.name')}>
          <WhaleLogo size={46} />
        </div>

        <nav className="th-nav">
          <button
            type="button"
            className={`th-nav-item ${view === 'downloads' ? 'active' : ''}`}
            onClick={() => switchCategory('downloading')}
          >
            <span className="th-nav-left">
              {view === 'downloads' ? (
                <span className="th-nav-icon-circle"><DownloadTrayIcon size={14} /></span>
              ) : (
                <DownloadTrayIcon size={19} />
              )}
              {t('nav.download')}
            </span>
            {downloadingCount > 0 && <span className="th-badge">{downloadingCount}</span>}
          </button>
          <button
            type="button"
            className={`th-nav-item ${view === 'projects' ? 'active' : ''}`}
            onClick={openProjects}
          >
            <span className="th-nav-left"><LayersIcon size={19} />{t('nav.projects')}</span>
          </button>
        </nav>

        <div className="th-side-bottom">
          <button
            type="button"
            className={`th-side-trash ${view === 'downloads' && category === 'trash' ? 'active' : ''}`}
            onClick={() => switchCategory('trash')}
          >
            <TrashIcon size={16} />
            <span>{t('tab.trash')}</span>
            {trashCount > 0 && <span className="th-side-trash-count">{trashCount}</span>}
          </button>
        </div>
      </aside>

      <div className="th-workspace">
        <header className="th-topbar">
          <div className="th-topbar-left">
            {view === 'downloads' && (
              <>
                <div className="th-search-box th-top-search">
                  <SearchIcon size={15} />
                  <input
                    value={keyword}
                    onChange={(e) => setKeyword(e.target.value)}
                    placeholder={t('action.searchPlaceholder')}
                  />
                  {keyword && (
                    <button
                      type="button"
                      className="th-search-clear"
                      title={t('action.clearSearch')}
                      aria-label={t('action.clearSearch')}
                      onClick={() => setKeyword('')}
                    >
                      <CloseIcon size={12} />
                    </button>
                  )}
                </div>
                <button
                  type="button"
                  className="th-new-soft-btn"
                  title={t('newtask.title')}
                  onClick={() => setShowNewTask(true)}
                >
                  <span className="th-new-plus">+</span>
                  {t('action.newShort')}
                </button>
              </>
            )}
          </div>

          <div className="th-topbar-right">
            <button
              type="button"
              className="th-top-tool-btn"
              title={t('tip.settings')}
              onClick={() => openSettings('general')}
            >
              <GearIcon size={20} />
            </button>
            {needsCustomWindowControls() && <WindowControls />}
          </div>
        </header>

        <div className="th-main">
          <div ref={viewAnimRef} className="th-view-body">
          {view === 'downloads' ? (
            <>
              <div className="th-tabs-row">
                <div className="th-tabs">
                  <button
                    type="button"
                    className={`th-tab ${category === 'downloading' ? 'active' : ''}`}
                    onClick={() => switchCategory('downloading')}
                  >
                    <span className="th-tab-label">{t('tab.downloading')}</span>
                    <span className="th-tab-count">{downloadingCount}</span>
                  </button>
                  <button
                    type="button"
                    className={`th-tab ${category === 'completed' ? 'active' : ''}`}
                    onClick={() => switchCategory('completed')}
                  >
                    <span className="th-tab-label">{t('tab.completed')}</span>
                    <span className="th-tab-count">{completedCount}</span>
                  </button>
                  {category === 'history' && (
                    <button type="button" className="th-tab active" onClick={() => switchCategory('history')}>
                      <span className="th-tab-label">{t('tab.history')}</span>
                    </button>
                  )}
                  {category === 'trash' && (
                    <button type="button" className="th-tab active" onClick={() => switchCategory('trash')}>
                      <span className="th-tab-label">{t('tab.trash')}</span>
                      {trashCount > 0 && <span className="th-tab-count">{trashCount}</span>}
                    </button>
                  )}
                </div>

                <div className="th-tabs-right">
                  <button
                    type="button"
                    className="th-sq-btn"
                    title={t('action.openOutputDir')}
                    disabled={!outputDir}
                    onClick={() => void handleAction(() => api.openFileLocation(outputDir))}
                  >
                    <FolderIcon size={17} />
                  </button>
                  <button
                    type="button"
                    className="th-sq-btn"
                    title={t('action.clearInvalid')}
                    onClick={() => void handleClearInvalid()}
                  >
                    <BroomIcon size={17} />
                  </button>
                  <div className="th-more-wrap">
                    <button
                      type="button"
                      className={`th-sq-btn ${moreMenuOpen ? 'active' : ''}`}
                      title={t('action.more')}
                      onClick={() => { setFilterMenuOpen(false); setMoreMenuOpen((v) => !v); }}
                    >
                      <MoreIcon size={18} />
                    </button>
                    {moreMenuOpen && (
                      <>
                        <div className="th-menu-backdrop" onClick={() => setMoreMenuOpen(false)} />
                        <div className="th-filter-menu th-more-menu">
                          {category !== 'trash' && category !== 'completed' && (
                            <button
                              type="button"
                              className="th-filter-opt"
                              onClick={() => { setMoreMenuOpen(false); void handleAction(api.resumeAll); }}
                            >
                              <span>{t('action.allStart')}</span>
                            </button>
                          )}
                          {(category === 'downloading' || category === 'history') && (
                            <button
                              type="button"
                              className="th-filter-opt"
                              onClick={() => { setMoreMenuOpen(false); void handleAction(api.pauseAll); }}
                            >
                              <span>{t('action.allPause')}</span>
                            </button>
                          )}
                          <div className="th-context-sep" />
                          <button
                            type="button"
                            className="th-filter-opt"
                            onClick={() => { setMoreMenuOpen(false); setSelectedIds(filteredTasks.map((x) => x.id)); }}
                          >
                            <span>{t('ctx.selectAll')}</span>
                          </button>
                          {category === 'history' ? (
                            <button
                              type="button"
                              className="th-filter-opt"
                              onClick={() => switchCategory('downloading')}
                            >
                              <span>{t('tab.downloading')}</span>
                            </button>
                          ) : (
                            <button
                              type="button"
                              className="th-filter-opt"
                              onClick={() => switchCategory('history')}
                            >
                              <span>{t('tab.history')}</span>
                            </button>
                          )}
                          {category !== 'trash' && (
                            <button
                              type="button"
                              className="th-filter-opt"
                              onClick={() => { setMoreMenuOpen(false); toggleSort(); }}
                            >
                              <span>{t(sortDesc ? 'action.sortNewestFirst' : 'action.sortOldestFirst')}</span>
                              <CheckIcon size={13} />
                            </button>
                          )}
                          {category === 'completed' && (
                            <>
                              <div className="th-context-sep" />
                              <button
                                type="button"
                                className="th-filter-opt"
                                disabled={completedCount === 0}
                                onClick={() => { setMoreMenuOpen(false); void handleAction(api.clearCompleted); }}
                              >
                                <span>{t('action.clearCompleted')}</span>
                              </button>
                            </>
                          )}
                          {category === 'trash' && (
                            <>
                              <div className="th-context-sep" />
                              <button
                                type="button"
                                className="th-filter-opt danger"
                                disabled={trashCount === 0}
                                onClick={() => {
                                  setMoreMenuOpen(false);
                                  setDeleteFiles(false);
                                  setConfirmState({ ids: [], action: 'clearTrash' });
                                }}
                              >
                                <span>{t('action.clearTrash')}</span>
                              </button>
                            </>
                          )}
                        </div>
                      </>
                    )}
                  </div>
                </div>
              </div>

              <div className="th-action-row">
                {renderSummary()}

                <div className="th-action-right">
                  <div className="th-action-buttons">
                    {(category === 'downloading' || category === 'history') && (
                      <>
                        <button
                          type="button"
                          className="th-outline-btn"
                          disabled={hasSelection ? selectedRunningIds.length === 0 : globalRunningCount === 0}
                          title={hasSelection ? t('action.pause') : t('action.allPause')}
                          onClick={() => void handleBatchPause()}
                        >
                          <PauseLinesIcon size={15} />{t('action.pause')}
                        </button>
                        <button
                          type="button"
                          className="th-outline-btn"
                          disabled={hasSelection ? selectedResumable.length === 0 : (category === 'downloading' ? globalResumableCount === 0 : true)}
                          title={hasSelection ? t('action.start') : t('action.allStart')}
                          onClick={() => void handleBatchStart()}
                        >
                          <ArrowDownIcon size={15} />{t('action.start')}
                        </button>
                      </>
                    )}

                    {category === 'completed' && (
                      <button
                        type="button"
                        className="th-outline-btn"
                        disabled={!(selectedViewTasks.length === 1 && selectedViewTasks[0].status === 'completed')}
                        title={t('ctx.openFile')}
                        onClick={() => void handleOpenSelectedFile()}
                      >
                        <FileIcon size={15} />{t('ctx.openFile')}
                      </button>
                    )}

                    {category === 'trash' && (
                      <>
                        <button
                          type="button"
                          className="th-outline-btn"
                          disabled={!hasSelection}
                          title={t('ctx.restore')}
                          onClick={() => void handleRestore(selectedViewTasks.map((x) => x.id))}
                        >
                          <UndoIcon size={15} />{t('action.restore')}
                        </button>
                        <button
                          type="button"
                          className="th-outline-btn th-outline-danger"
                          disabled={trashCount === 0}
                          title={t('action.clearTrash')}
                          onClick={() => { setDeleteFiles(false); setConfirmState({ ids: [], action: 'clearTrash' }); }}
                        >
                          <TrashIcon size={15} />{t('action.clearTrash')}
                        </button>
                      </>
                    )}

                    {category !== 'trash' && (
                      <button
                        type="button"
                        className="th-outline-btn"
                        disabled={!hasSelection}
                        title={t('ctx.moveToTrash')}
                        onClick={() => void handleMoveToTrash(selectedViewTasks.map((x) => x.id))}
                      >
                        <TrashIcon size={15} />{t('action.delete')}
                      </button>
                    )}
                  </div>

                  {canShowFilterSort && (
                    <div className="th-view-toggles">
                      <div className="th-filter-wrap">
                        <button
                          type="button"
                          className={`th-sq-btn ${filterStatus !== 'all' || filterMenuOpen ? 'active' : ''}`}
                          title={t(`filter.${filterStatus}`)}
                          onClick={() => { setMoreMenuOpen(false); setFilterMenuOpen((v) => !v); }}
                        >
                          <FilterIcon size={16} />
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
                        type="button"
                        className="th-sq-btn"
                        onClick={toggleSort}
                        title={t(sortDesc ? 'action.sortNewestFirst' : 'action.sortOldestFirst')}
                      >
                        <SortIcon size={16} />
                      </button>
                    </div>
                  )}
                </div>
              </div>

              <div
                ref={listAnimRef}
                className={`th-table-wrap ${filteredTasks.length === 0 ? 'is-empty' : ''}`}
                onContextMenu={(e) => e.preventDefault()}
                onScroll={() => { if (ctxMenu) setCtxMenu(null); }}
                onClick={(e) => {
                  if (!(e.target as HTMLElement).closest('.th-task-item')) setSelectedIds([]);
                }}
              >
                {filteredTasks.length === 0 ? (
                  <div className="th-empty th-empty-plain">
                    <div className="th-empty-icon"><WhaleLogo size={44} /></div>
                    <div className="th-empty-title">
                      {category === 'trash' ? t('tab.trash') : nonTrashTasks.length === 0 ? t('empty.title') : t('empty.filteredTitle')}
                    </div>
                    {category !== 'trash' && <div className="th-empty-sub">{t('empty.sub')}</div>}
                    {category !== 'trash' && (
                      <button className="th-btn th-btn-primary th-empty-btn" onClick={() => setShowNewTask(true)}>
                        ＋ {t('empty.createBtn')}
                      </button>
                    )}
                  </div>
                ) : (
                  filteredTasks.map((x) => {
                    const running = isActiveStatus(x.status);
                    const canResume = canResumeStatus(x.status);
                    const trashed = x.trashedAt > 0;
                    const plats = x.platforms ?? [];
                    const barClass = x.status === 'completed'
                      ? 'done'
                      : x.status === 'paused'
                        ? 'paused'
                        : x.status === 'error'
                          ? 'error'
                          : '';
                    const fileName = baseName(x.filePath) || x.displayName;
                    const refSummary = (x.refInput || x.repo || '').split('\n').map((s) => s.trim()).filter(Boolean).join(', ');
                    const showSpeed = !trashed && x.status === 'downloading' && x.speedBps > 0;
                    const etaSec = showSpeed && x.totalBytes > 0
                      ? Math.max(0, (x.totalBytes - x.downloadedBytes) / x.speedBps)
                      : null;
                    const layersTotal = x.totalLayers > 0 ? x.totalLayers : '-';
                    return (
                      <div
                        className={`th-task-item ${selectedSet.has(x.id) ? 'selected' : ''}`}
                        key={x.id}
                        onClick={(e) => handleRowClick(e, x.id)}
                        onContextMenu={(e) => handleRowContextMenu(e, x)}
                      >
                        <div className="th-task-row">
                          <div
                            className="th-name-cell"
                            onDoubleClick={() => { if (x.status === 'completed') void handleAction(() => api.openFile(x.filePath)); }}
                          >
                            <div className="th-task-icon"><TarFileIcon size={44} /></div>
                          </div>

                          <div className="th-task-body">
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
                              <div
                                className="th-task-title"
                                title={`${x.displayName}\n${x.refInput}`}
                                onDoubleClick={() => { if (x.status === 'completed') void handleAction(() => api.openFile(x.filePath)); }}
                              >
                                {fileName}
                              </div>
                            )}

                            <div className="th-progress-line th-card-progress" title={`${x.progress.toFixed(2)}%`}>
                              <div
                                className={`th-progress-fill th-card-progress-fill ${barClass}${running ? ' th-progress-active' : ''}`}
                                style={{ width: `${Math.min(100, Math.max(0, x.progress))}%` }}
                              />
                            </div>

                            <div className="th-card-meta">
                              <div className="th-card-meta-left">
                                {x.status === 'completed' ? (
                                  <>
                                    <span>{formatBytesCompact(x.totalBytes || x.downloadedBytes)}</span>
                                    <span className="th-meta-dot">·</span>
                                    <span>{formatDateTime(x.finishedAt || x.createdAt)}</span>
                                  </>
                                ) : (
                                  <>
                                    <span>{t('task.downloadedLayers', { done: x.completedLayers, total: layersTotal })}</span>
                                    <span className="th-meta-arrow">›</span>
                                    <span>
                                      {x.totalBytes > 0
                                        ? `${formatBytesCompact(x.downloadedBytes)}/${formatBytesCompact(x.totalBytes)}`
                                        : `${formatBytesCompact(x.downloadedBytes)} · ${t('task.calculating')}`}
                                    </span>
                                  </>
                                )}
                              </div>
                              <div className="th-card-meta-right">
                                {showSpeed ? (
                                  <>
                                    {etaSec !== null && <span className="th-card-eta">{t('task.remaining', { time: formatDuration(etaSec) })}</span>}
                                    <span className="th-card-speed">{formatBytesCompact(x.speedBps)}/s</span>
                                  </>
                                ) : (
                                  <span className={`th-status-label st-${trashed ? 'paused' : x.status}`} title={x.statusText}>
                                    {trashed ? t('tab.trash') : t(statusKey(x.status))}
                                  </span>
                                )}
                              </div>
                            </div>

                            {x.error ? (
                              <div className="th-card-sub th-card-error" title={x.error}>
                                {t('task.failReason')}{x.error}
                              </div>
                            ) : (
                              <div className="th-card-sub" title={`${refSummary}${x.mirror ? `\n${x.mirror}` : ''}\n${x.filePath}`}>
                                {plats.length > 0 && (
                                  <span className="th-card-plats">
                                    {plats.slice(0, 4).map((pl) => (
                                      <span className="th-card-plat" key={pl}>{pl}</span>
                                    ))}
                                    {plats.length > 4 && <span className="th-card-plat">+{plats.length - 4}</span>}
                                  </span>
                                )}
                                <span className="th-card-ref">{refSummary || x.filePath}</span>
                              </div>
                            )}
                          </div>

                          <div className="th-task-side" onClick={(e) => e.stopPropagation()}>
                            <div className="th-row-actions">
                              {trashed ? (
                                <button
                                  type="button"
                                  className="th-icon-btn th-icon-danger"
                                  title={t('ctx.deleteForever')}
                                  onClick={() => { setDeleteFiles(false); setConfirmState({ ids: [x.id], action: 'delete' }); }}
                                >
                                  <TrashIcon size={15} />
                                </button>
                              ) : (
                                <>
                                  {x.status === 'completed' && (
                                    <button
                                      type="button"
                                      className="th-icon-btn"
                                      title={t('ctx.openFile')}
                                      onClick={() => void handleAction(() => api.openFile(x.filePath))}
                                    >
                                      <FileIcon size={15} />
                                    </button>
                                  )}
                                  <button
                                    type="button"
                                    className="th-icon-btn"
                                    title={revealLabel}
                                    onClick={() => void handleAction(() => api.openFileLocation(x.filePath))}
                                  >
                                    <FolderIcon size={16} />
                                  </button>
                                  <button
                                    type="button"
                                    className="th-icon-btn"
                                    title={t('ctx.detail')}
                                    onClick={() => setDetailTaskId(x.id)}
                                  >
                                    <InfoIcon size={16} />
                                  </button>
                                  <button
                                    type="button"
                                    className="th-icon-btn th-icon-danger"
                                    title={t('ctx.moveToTrash')}
                                    onClick={() => void handleMoveToTrash([x.id])}
                                  >
                                    <TrashIcon size={15} />
                                  </button>
                                </>
                              )}
                            </div>

                            <div className="th-card-primary">
                              {trashed ? (
                                <button
                                  type="button"
                                  className="th-card-primary-btn"
                                  title={t('ctx.restore')}
                                  onClick={() => void handleRestore([x.id])}
                                >
                                  <UndoIcon size={19} />
                                </button>
                              ) : running ? (
                                <button
                                  type="button"
                                  className="th-card-primary-btn"
                                  title={t('tip.pause')}
                                  onClick={() => void handleAction(() => api.pauseTask(x.id))}
                                >
                                  <PauseLinesIcon size={20} />
                                </button>
                              ) : canResume ? (
                                <button
                                  type="button"
                                  className="th-card-primary-btn"
                                  title={x.status === 'error' ? t('tip.retry') : t('tip.resume')}
                                  onClick={() => void handleAction(() =>
                                    x.status === 'paused' ? api.resumeTask(x.id) : api.retryTask(x.id),
                                  )}
                                >
                                  <ArrowDownIcon size={21} />
                                </button>
                              ) : (
                                <button
                                  type="button"
                                  className="th-card-primary-btn"
                                  title={revealLabel}
                                  onClick={() => void handleAction(() => api.openFileLocation(x.filePath))}
                                >
                                  <FolderIcon size={20} />
                                </button>
                              )}
                            </div>
                          </div>
                        </div>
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
          </div>

          <footer className="th-statusbar">
            <div className="th-status-left">
              <span>{t('statusbar.pool')} {activeWorkers}/{maxWorkers}</span>
            </div>
            <button
              type="button"
              className="th-status-dir-btn"
              title={outputDir ? `${t('action.openOutputDir')}：${outputDir}` : undefined}
              disabled={!outputDir}
              onClick={() => void handleAction(() => api.openFileLocation(outputDir))}
            >
              {t('statusbar.dir')}：{outputDir || '-'}
            </button>
          </footer>
        </div>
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
        <ModalShell
          size="sm"
          title={
            confirmState.action === 'clearTrash'
              ? t('confirm.clearTrashTitle')
              : t('confirm.deleteForeverTitle', { count: confirmState.ids.length })
          }
          onClose={() => setConfirmState(null)}
          footer={(close) => (
            <>
              <button type="button" className="th-btn th-btn-ghost" onClick={close}>{t('btn.cancel')}</button>
              <button type="button" className="th-btn th-btn-danger" onClick={() => void handleConfirmAction()}>{t('btn.confirm')}</button>
            </>
          )}
        >
          <p className="th-confirm-desc">{t('confirm.deleteForeverTip')}</p>
          {confirmState.action === 'delete' && (
            <label className="th-check th-confirm-check">
              <input type="checkbox" checked={deleteFiles} onChange={(e) => setDeleteFiles(e.target.checked)} />
              {t('confirm.deleteFile')}
            </label>
          )}
        </ModalShell>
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
