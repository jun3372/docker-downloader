import { Events } from '@wailsio/runtime';
import { DownloadService, ProjectService } from '../bindings/github.com/jun3372/docker-downloader/internal/services';
import type { ComposeFileSelection } from '../bindings/github.com/jun3372/docker-downloader/internal/services/models';
import type {
  Project,
  Service,
  ServiceInput,
  ComposeParseResult,
  ImportResult,
} from '../bindings/github.com/jun3372/docker-downloader/internal/projects/models';
import type {
  TaskInfo,
  Settings,
  Snapshot,
  MirrorTestResult,
  ImageInspectResult,
  LayerInfo,
  ImageSpec,
  BundleImageInfo,
  PlatformInfo,
} from '../bindings/github.com/jun3372/docker-downloader/internal/downloader/models';

export type {
  TaskInfo,
  Settings,
  Snapshot,
  MirrorTestResult,
  ImageInspectResult,
  LayerInfo,
  ImageSpec,
  BundleImageInfo,
  PlatformInfo,
  Project,
  Service,
  ServiceInput,
  ComposeParseResult,
  ImportResult,
  ComposeFileSelection,
};

export const api = {
  inspectImage: (imageRef: string) => DownloadService.InspectImage(imageRef),
  createTasks: (input: string, platforms: string[], outputDir: string, fileName: string) =>
    DownloadService.CreateTasks(input, platforms, outputDir, fileName),
  createBundleTask: (specs: ImageSpec[], outputDir: string, fileName: string) =>
    DownloadService.CreateBundleTask(specs, outputDir, fileName),
  pauseTask: (id: string) => DownloadService.PauseTask(id),
  resumeTask: (id: string) => DownloadService.ResumeTask(id),
  retryTask: (id: string) => DownloadService.RetryTask(id),
  cancelTask: (id: string) => DownloadService.CancelTask(id),
  removeTask: (id: string, deleteFiles: boolean) => DownloadService.RemoveTask(id, deleteFiles),
  moveToTrash: (id: string) => DownloadService.MoveToTrash(id),
  restoreFromTrash: (id: string) => DownloadService.RestoreFromTrash(id),
  renameTask: (id: string, newName: string) => DownloadService.RenameTask(id, newName),
  moveTaskFile: (id: string, destDir: string) => DownloadService.MoveTaskFile(id, destDir),
  clearInvalidTasks: () => DownloadService.ClearInvalidTasks(),
  clearTrash: () => DownloadService.ClearTrash(),
  clearCompleted: () => DownloadService.ClearCompleted(),
  pauseAll: () => DownloadService.PauseAll(),
  resumeAll: () => DownloadService.ResumeAll(),
  getTasks: () => DownloadService.GetTasks(),
  getSettings: () => DownloadService.GetSettings(),
  saveSettings: (s: Settings) => DownloadService.SaveSettings(s),
  testMirrors: (mirrors: string[]) => DownloadService.TestMirrors(mirrors),
  chooseDirectory: () => DownloadService.ChooseDirectory(),
  chooseTargetFile: () => DownloadService.ChooseTargetFile(),
  openFile: (path: string) => DownloadService.OpenFile(path),
  openFileLocation: (path: string) => DownloadService.OpenFileLocation(path),

  listProjects: () => ProjectService.ListProjects(),
  getProject: (id: string) => ProjectService.GetProject(id),
  createProject: (name: string, description: string) => ProjectService.CreateProject(name, description),
  updateProject: (id: string, name: string, description: string) => ProjectService.UpdateProject(id, name, description),
  deleteProject: (id: string) => ProjectService.DeleteProject(id),
  createService: (projectId: string, input: ServiceInput) => ProjectService.CreateService(projectId, input),
  updateService: (id: string, input: ServiceInput) => ProjectService.UpdateService(id, input),
  deleteService: (id: string) => ProjectService.DeleteService(id),
  parseCompose: (contents: string[], envContent: string, projectId: string) =>
    ProjectService.ParseCompose(contents, envContent, projectId),
  importCompose: (projectId: string, contents: string[], envContent: string, conflictMode: string) =>
    ProjectService.ImportCompose(projectId, contents, envContent, conflictMode),
  exportCompose: (projectId: string) => ProjectService.ExportCompose(projectId),
  chooseComposeFiles: () => ProjectService.ChooseComposeFiles(),
  saveComposeFile: (defaultName: string, content: string) => ProjectService.SaveComposeFile(defaultName, content),
};

export function onProgress(cb: (snap: Snapshot) => void): () => void {
  return Events.On('download:progress', (ev) => {
    if (ev && ev.data) {
      cb(ev.data as unknown as Snapshot);
    }
  });
}
