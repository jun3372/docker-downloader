import { useState } from 'react';
import type { LayerInfo, TaskInfo } from '../api';
import { usePrefs } from '../i18n';
import { formatBytes, formatDateTime, formatSpeed, isActiveStatus, statusKey } from '../utils';
import { CloseIcon, CopyIcon } from './Icons';
import { DRAWER_EXIT_MS, useDelayedClose, useOverlayStack } from './ModalShell';

type DetailTab = 'detail' | 'layers';

interface Props {
  task: TaskInfo;
  onCopy: (text: string) => void;
  onClose: () => void;
}

function mirrorHost(mirror: string): string {
  if (!mirror) return '-';
  return mirror.replace(/^https?:\/\//, '').replace(/\/+$/, '');
}

function layerStatusKey(status: string): string {
  if (status === 'completed' || status === 'downloading' || status === 'paused' || status === 'error') {
    return statusKey(status);
  }
  return 'status.waiting';
}

function LayerRow({ layer, onCopy, showOwners }: { layer: LayerInfo; onCopy: (text: string) => void; showOwners: boolean }) {
  const { t } = usePrefs();
  const barClass = layer.status === 'completed' ? 'done' : layer.status === 'paused' ? 'paused' : '';
  const owners = layer.imageTags || [];
  return (
    <div className="th-layer-item">
      <div className="th-layer-cell th-layer-name-cell">
        <button
          type="button"
          className="th-layer-name-btn mono"
          title={`${layer.digest}\n${t('btn.copy')}`}
          onClick={() => onCopy(layer.digest)}
        >
          {layer.isConfig ? 'config' : `#${layer.index}`} {layer.shortDigest}
        </button>
        <span className={`th-status-label st-${layer.status === 'waiting' ? 'queued' : layer.status}`}>
          {t(layerStatusKey(layer.status))}
        </span>
        {showOwners && owners.length > 0 && (
          <span className="th-layer-owners" title={owners.join(' / ')}>
            {owners.length > 1 ? `${t('detail.layerShared')}: ` : ''}
            {owners.map((o) => o.split('/').pop()).join('、')}
          </span>
        )}
      </div>
      <div className="th-layer-cell">
        <div className="th-progress-line">
          <div className={`th-progress-fill ${barClass}`} style={{ width: `${Math.min(100, Math.max(0, layer.progress))}%` }} />
        </div>
        <div className="th-layer-sub mono">
          {formatBytes(layer.downloaded)} / {formatBytes(layer.size)} · {layer.progress.toFixed(0)}%
        </div>
      </div>
      <div className="th-layer-cell th-layer-speed mono">
        {layer.status === 'downloading' ? formatSpeed(layer.speedBps) : '-'}
      </div>
      <div className="th-layer-cell th-layer-mirror mono" title={layer.mirror || undefined}>
        {mirrorHost(layer.mirror)}
      </div>
    </div>
  );
}

export default function TaskDetailModal({ task, onCopy, onClose }: Props) {
  const { t } = usePrefs();
  const [tab, setTab] = useState<DetailTab>('detail');
  const [layerFilter, setLayerFilter] = useState<string>('');

  const { closing, requestClose } = useDelayedClose(onClose, DRAWER_EXIT_MS);
  useOverlayStack(requestClose);

  const total = task.totalBytes > 0 ? formatBytes(task.totalBytes) : t('task.calculating');
  const downloaded = formatBytes(task.downloadedBytes);
  const barClass = task.status === 'completed' ? 'done' : task.status === 'paused' ? 'paused' : '';
  const images = task.images || [];
  const isMulti = images.length > 1;
  const layersAll = (task.layers || []).filter((l) => !l.isConfig);
  const layers = isMulti && layerFilter
    ? layersAll.filter((l) => (l.imageTags || []).includes(layerFilter))
    : layersAll;

  return (
    <div
      className={`th-drawer-mask${closing ? ' is-closing' : ''}`}
      onMouseDown={(e) => { if (e.target === e.currentTarget) requestClose(); }}
    >
      <div className={`th-detail-drawer ${tab === 'layers' ? 'th-detail-drawer-wide' : ''}${closing ? ' is-closing' : ''}`}>
        <div className="th-drawer-header">
          <div className="th-drawer-title">{t('detail.title')}</div>
          <button type="button" className="th-modal-close" onClick={requestClose} title={t('btn.cancel')}>
            <CloseIcon size={16} />
          </button>
        </div>

        <div className="th-drawer-tabs">
          <button
            type="button"
            className={`th-drawer-tab ${tab === 'detail' ? 'active' : ''}`}
            onClick={() => setTab('detail')}
          >
            {t('detail.tabInfo')}
          </button>
          <button
            type="button"
            className={`th-drawer-tab ${tab === 'layers' ? 'active' : ''}`}
            onClick={() => setTab('layers')}
          >
            {t('detail.tabLayers')}
            {task.totalLayers > 0 && (
              <span className="th-drawer-tab-count">{task.completedLayers}/{task.totalLayers}</span>
            )}
          </button>
        </div>

        <div className="th-drawer-body">
          {tab === 'detail' ? (
            <div className="th-detail-tab-content">
              <div className="th-detail-overview">
                <div className="th-detail-overview-top">
                  <span className="th-detail-overview-name">{isMulti ? t('detail.imagesOverview', { count: images.length }) : task.displayName}</span>
                  <span className={`th-status-label st-${task.status}`}>{t(statusKey(task.status))}</span>
                </div>
                {task.statusText && <div className="th-detail-overview-sub">{task.statusText}</div>}
                <div className="th-detail-overview-bar">
                  <div className="th-progress-line">
                    <div className={`th-progress-fill ${barClass}${isActiveStatus(task.status) ? ' th-progress-active' : ''}`} style={{ width: `${Math.min(100, Math.max(0, task.progress))}%` }} />
                  </div>
                </div>
                <div className="th-detail-overview-meta mono">
                  <span>{downloaded} / {total} · {task.progress.toFixed(1)}%</span>
                  {task.status === 'downloading' && <span className="th-detail-speed">{formatSpeed(task.speedBps)}</span>}
                </div>
              </div>

              {task.error && (
                <div className="th-alert-error th-detail-err-box">
                  <div className="th-alert-error-msg">{task.error}</div>
                </div>
              )}

              {isMulti && (
                <div className="th-bundle-section">
                  <div className="th-bundle-sec-title">{t('detail.includedImages', { count: images.length })}</div>
                  <div className="th-bundle-img-list">
                    {images.map((img) => (
                      <div className="th-bundle-img-card" key={img.ref}>
                        <div className="th-bundle-img-head">
                          <strong className="th-bundle-img-name" title={img.ref}>{img.displayName}</strong>
                          {img.mirror && <span className="th-bundle-img-mirror" title={img.mirror}>{mirrorHost(img.mirror)}</span>}
                        </div>
                        <div className="th-summary-plats">
                          {(img.platforms ?? []).map((p) => <em key={p} className="th-plat-tag">{p}</em>)}
                        </div>
                        <div className="th-progress-line">
                          <div className="th-progress-fill" style={{ width: `${Math.min(100, Math.max(0, img.progress))}%` }} />
                        </div>
                        <div className="th-bundle-img-foot mono">
                          <span>{t('detail.layerCountDone', { done: img.completedLayers, total: img.totalLayers })}</span>
                          <span>{formatBytes(img.downloadedBytes)} / {formatBytes(img.totalBytes)} · {img.progress.toFixed(0)}%</span>
                        </div>
                      </div>
                    ))}
                  </div>
                </div>
              )}

              <div className="th-detail-list">
                {!isMulti && (
                  <>
                    <div className="th-detail-row">
                      <span className="th-detail-label">{t('detail.name')}</span>
                      <span className="th-detail-value">{task.displayName}</span>
                    </div>
                    <div className="th-detail-row">
                      <span className="th-detail-label">{t('detail.ref')}</span>
                      <span className="th-detail-value mono path-line">
                        <span className="path-text">{task.refInput || task.repoTag}</span>
                        {(task.refInput || task.repoTag) && (
                          <button
                            type="button"
                            className="th-detail-copy-btn"
                            title={t('btn.copy')}
                            aria-label={t('btn.copy')}
                            onClick={() => onCopy(task.refInput || task.repoTag)}
                          >
                            <CopyIcon size={15} />
                          </button>
                        )}
                      </span>
                    </div>
                    <div className="th-detail-row">
                      <span className="th-detail-label">{t('detail.platforms')}</span>
                      <span className="th-detail-value">{(task.platforms || []).join(', ') || '-'}</span>
                    </div>
                    <div className="th-detail-row">
                      <span className="th-detail-label">{t('detail.layers')}</span>
                      <span className="th-detail-value">{task.completedLayers} / {task.totalLayers}</span>
                    </div>
                  </>
                )}
                <div className="th-detail-row">
                  <span className="th-detail-label">{t('detail.filePath')}</span>
                  <span className="th-detail-value path-line">
                    <span className="path-text">{task.filePath || '-'}</span>
                    {task.filePath && (
                      <button
                        type="button"
                        className="th-detail-copy-btn"
                        title={t('btn.copy')}
                        aria-label={t('btn.copy')}
                        onClick={() => onCopy(task.filePath)}
                      >
                        <CopyIcon size={15} />
                      </button>
                    )}
                  </span>
                </div>
                <div className="th-detail-row">
                  <span className="th-detail-label">{t('detail.outputDir')}</span>
                  <span className="th-detail-value">{task.outputDir || '-'}</span>
                </div>
                {task.maxWorkers > 0 && (
                  <div className="th-detail-row">
                    <span className="th-detail-label">{t('detail.workerPool')}</span>
                    <span className="th-detail-value mono">{task.activeWorkers} / {task.maxWorkers}</span>
                  </div>
                )}
                <div className="th-detail-row">
                  <span className="th-detail-label">{t('detail.mirror')}</span>
                  <span className="th-detail-value mono">{task.mirror || '-'}</span>
                </div>
                <div className="th-detail-row">
                  <span className="th-detail-label">{t('detail.createdAt')}</span>
                  <span className="th-detail-value">{formatDateTime(task.createdAt)}</span>
                </div>
                <div className="th-detail-row">
                  <span className="th-detail-label">{t('detail.finishedAt')}</span>
                  <span className="th-detail-value">{formatDateTime(task.finishedAt)}</span>
                </div>
                <div className="th-detail-row">
                  <span className="th-detail-label">{t('detail.id')}</span>
                  <span className="th-detail-value mono muted-text">{task.id}</span>
                </div>
              </div>
            </div>
          ) : layersAll.length === 0 ? (
            <div className="th-layer-empty">{t('detail.layersEmpty')}</div>
          ) : (
            <div className="th-layer-wrap">
              <div className="th-layer-summary">{t('detail.layersSummary', { done: task.completedLayers, total: task.totalLayers })}</div>
              {isMulti && (
                <div className="th-layer-filter">
                  <button
                    type="button"
                    className={`th-layer-filter-chip ${layerFilter === '' ? 'active' : ''}`}
                    onClick={() => setLayerFilter('')}
                  >
                    {t('filter.all')}
                  </button>
                  {images.map((img) => (
                    <button
                      key={img.ref}
                      type="button"
                      className={`th-layer-filter-chip ${layerFilter === img.displayName ? 'active' : ''}`}
                      onClick={() => setLayerFilter(img.displayName)}
                    >
                      {img.displayName}
                    </button>
                  ))}
                </div>
              )}
              <div className="th-layer-head th-layer-grid">
                <span>{t('detail.layerName')}</span>
                <span>{t('detail.layerProgress')}</span>
                <span className="th-layer-speed">{t('detail.layerSpeed')}</span>
                <span>{t('detail.layerMirror')}</span>
              </div>
              <div className="th-layer-list">
                {layers.map((l) => (
                  <LayerRow key={l.digest} layer={l} onCopy={onCopy} showOwners={isMulti} />
                ))}
              </div>
              <div className="th-layer-tip">{t('detail.layerCopyTip')}</div>
            </div>
          )}
        </div>

        <div className="th-drawer-footer">
          <button type="button" className="th-btn th-btn-primary" onClick={requestClose}>
            {t('btn.confirm')}
          </button>
        </div>
      </div>
    </div>
  );
}
