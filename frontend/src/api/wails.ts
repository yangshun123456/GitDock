import * as AppBindings from '../../wailsjs/go/main/App'
import { BrowserOpenURL, EventsOn, OnFileDrop, OnFileDropOff } from '../../wailsjs/runtime/runtime'

export interface ShellOption {
  id: string
  name: string
  path: string
}

export interface EnvInfo {
  os: string
  gitVersion: string
  gitError: string
  defaultScanDir: string
  shells: ShellOption[]
}

export type AIProtocol = 'openai' | 'anthropic' | 'gemini'

export interface AIConfig {
  protocol: AIProtocol | string
  provider: string
  baseUrl: string
  apiKey: string
  model: string
  commitStyle: 'conventional-zh' | 'concise-zh' | 'conventional-en' | string
  detailedCommit?: boolean
}

export interface AITestResult {
  ok: boolean
  protocol: string
  model: string
  latencyMs: number
  message: string
}

export interface AICommitSuggestion {
  summary: string
  description: string
  sourceMode: string
}

export interface AIReviewIssue {
  severity: 'high' | 'medium' | 'low' | 'info' | string
  file: string
  title: string
  detail: string
  suggestion: string
}

export interface AIReviewReport {
  overallRisk: 'low' | 'medium' | 'high' | string
  summary: string
  sourceMode: string
  issues: AIReviewIssue[]
}

export interface AICommitExplanation {
  hash: string
  summary: string
  highlights: string[]
  impactModules: string[]
  risks: string[]
}

export interface AIConflictResolveRequest {
  filePath: string
  oursLabel: string
  theirsLabel: string
  baseCode: string
  oursCode: string
  theirsCode: string
  contextHint: string
}

export interface AIConflictSuggestion {
  resolvedCode: string
  explanation: string
  strategy: string
}

export interface AIPlannedGitCommand {
  args: string[]
  displayCmd: string
  explanation: string
  riskLevel: 'safe' | 'medium' | 'high' | string
}

export interface AIActionPlan {
  answer: string
  readOnly: boolean
  commands: AIPlannedGitCommand[]
}

export type PullStrategy = 'default' | 'ff-only' | 'rebase' | 'merge' | 'fetch'

export interface WorktreePrefs {
  copyEnvFiles: boolean
  inheritNeverCommit: boolean
}

export interface AppState {
  openRepos: string[]
  activeRepo: string
  theme: string
  defaultScanDir: string
  uiFontSize?: number
  codeFontSize?: number
  leftSidebarWidth?: number
  rightPanelWidth?: number
  defaultPullStrategy?: PullStrategy | string
  neverCommitFiles?: Record<string, string[]>
  activeWorktreeByMainRepo?: Record<string, string>
  worktreePrefs?: WorktreePrefs
  ai?: AIConfig
}

export interface RepoBrief {
  name: string
  path: string
}

export interface RepoState {
  mode: string
  conflictFiles: string[]
  pendingMessage: string
}

export interface BranchInfo {
  name: string
  fullName: string
  isCurrent: boolean
  isRemote: boolean
  remote: string
  upstream: string
  ahead: number
  behind: number
  hash: string
}

export interface StashEntry {
  ref: string
  hash: string
  message: string
  time: string
  date: string
}

export interface ChangedFile {
  path: string
  oldPath: string
  status: string
  staged: boolean
  unstaged: boolean
  conflicted: boolean
}

export interface RefBadge {
  name: string
  fullName: string
  kind: string
}

export interface CommitNode {
  hash: string
  shortHash: string
  parents: string[]
  author: string
  email: string
  timestamp: number
  relativeTime: string
  subject: string
  body: string
  refs: RefBadge[]
}

export interface GraphFilter {
  refs: string[]
  authors?: string[]
  query: string
  limit: number
  skip: number
}

export interface GraphPageResult {
  commits: CommitNode[]
  hasMore: boolean
}

export interface WorktreeInfo {
  path: string
  head: string
  branch: string
  branchRef: string
  isMain: boolean
  isCurrent: boolean
  isDetached: boolean
  isLocked: boolean
  lockReason: string
  isPrunable: boolean
  pruneReason: string
}

export type WorktreeCreateMode = 'new-branch' | 'existing-local' | 'remote-tracking'

export interface WorktreeCreateRequest {
  repoPath: string
  targetPath: string
  mode: WorktreeCreateMode | string
  branchName: string
  startPoint: string
  copyEnvFiles: boolean
}

export interface WorktreeCreateResult {
  result: OpResult
  path: string
  branch: string
  copiedEnvFiles: string[]
}

export interface WorktreeRemoveRequest {
  mainRepoPath: string
  targetPath: string
  force: boolean
  deleteBranch: boolean
  forceDeleteBranch: boolean
}

export interface WorktreeStatusSummary {
  exists: boolean
  changeCount: number
  untrackedCount: number
  branchMerged: boolean
  isProtectedBranch: boolean
  branch: string
}

export interface RepoSnapshot {
  repoPath: string
  repoName: string
  notGitRepo?: boolean
  currentBranch: string
  isDetached: boolean
  isEmpty: boolean
  upstream: string
  ahead: number
  behind: number
  remotes: string[]
  state: RepoState
  mainRepoPath?: string
  worktrees?: WorktreeInfo[]
  localBranches: BranchInfo[]
  remoteBranches: BranchInfo[]
  stashes: StashEntry[]
  tags: string[]
  authors?: string[]
  changes: ChangedFile[]
  graph: GraphPageResult
}

export interface DiffLine {
  oldLine: number
  newLine: number
  type: string
  content: string
}

export interface DiffHunk {
  header: string
  lines: DiffLine[]
}

export interface FileDiffResult {
  path: string
  oldPath: string
  status: string
  isBinary: boolean
  tooLarge: boolean
  hunks: DiffHunk[]
}

export interface BlameLine {
  line: number
  hash: string
  shortHash: string
  author: string
  email: string
  timestamp: number
  summary: string
  originalLine: number
  filename: string
  isUncommitted: boolean
}

export interface FileHistoryEntry {
  hash: string
  shortHash: string
  author: string
  email: string
  timestamp: number
  relativeTime: string
  subject: string
  body: string
  filePath: string
  oldPath: string
  status: string
  diff: FileDiffResult
}

export interface FileHistoryResult {
  mode: 'file' | 'range' | string
  filePath: string
  startLine: number
  endLine: number
  entries: FileHistoryEntry[]
  hasMore: boolean
}

export interface OpResult {
  success: boolean
  code: string
  message: string
  stdout: string
  stderr: string
}

export interface PreviewCommit {
  hash: string
  shortHash: string
  subject: string
  author: string
  relativeTime: string
}

export interface PushProgressEvent {
  repoPath: string
  stage: string
  percent: number
  detail: string
  rawLine: string
}

export interface CloneProgressEvent {
  repoUrl: string
  stage: string
  step: number
  percent: number
  overallPercent: number
  detail: string
  rawLine: string
}

export interface CloneResult {
  success: boolean
  code: string
  message: string
  repoPath: string
  stdout: string
  stderr: string
}

export interface PushPreview {
  currentBranch: string
  targetRemote: string
  targetRef: string
  command: string
  isNewUpstream: boolean
  behindCount: number
  totalCommits: number
  commits: PreviewCommit[]
  files: ChangedFile[]
  remotes: string[]
  warning: string
  blockedReason: string
}

export interface MergePreview {
  sourceBranch: string
  targetBranch: string
  command: string
  isFastForward: boolean
  alreadyMerged: boolean
  totalCommits: number
  commits: PreviewCommit[]
  files: ChangedFile[]
  warning: string
  blockedReason: string
}

export interface ConflictFileDetail {
  path: string
  kind: 'content' | 'delete_modify' | 'binary' | string
  baseContent: string
  oursContent: string
  theirsContent: string
  workContent: string
  oursExists: boolean
  theirsExists: boolean
  oursLabel: string
  theirsLabel: string
  isBinary: boolean
  tooLarge: boolean
}

export interface FileEntry {
  name: string
  relPath: string
  isDir: boolean
  size: number
  isIgnored?: boolean
}

export interface InkscapeInfo {
  available: boolean
  path: string
  version: string
}

export interface TextFileContent {
  relPath: string
  content: string
  size: number
  tooLarge: boolean
  isBinary: boolean
  isImage?: boolean
  mimeType?: string
  dataUrl?: string
}

export interface ImportPathCandidate {
  label: string
  insertText: string
  relPath: string
  isDir: boolean
}

export interface ExportedSymbol {
  name: string
  kind: string
  detail: string
  line: number
  col: number
}

export interface SymbolLocation {
  relPath: string
  line: number
  col: number
  endCol: number
  preview: string
  kind: string
}

export interface SymbolSearchResult {
  definitions: SymbolLocation[]
  references: SymbolLocation[]
  truncated: boolean
}

export interface SessionInfo {
  sessionId: string
  repoPath: string
  title: string
  shellName: string
  running: boolean
}

export interface TerminalOutputEvent {
  sessionId: string
  data: string
}

export interface TerminalExitEvent {
  sessionId: string
  exitCode: number
}

export const getEnvironmentInfo = (): Promise<EnvInfo> => AppBindings.GetEnvironmentInfo()
export const loadAppState = (): Promise<AppState> => AppBindings.LoadAppState()
export const saveAppState = (st: AppState): Promise<void> => AppBindings.SaveAppState(st as any)
export const pickRepoDirectory = (): Promise<string> => AppBindings.PickRepoDirectory()
export const pickScanDirectory = (): Promise<string> => AppBindings.PickScanDirectory()

export const pickCloneDirectory = (): Promise<string> => AppBindings.PickCloneDirectory()

export const cloneRepository = (
  repoUrl: string,
  parentDir: string,
  folderName: string,
  branch: string
): Promise<CloneResult> => AppBindings.CloneRepository(repoUrl, parentDir, folderName, branch)
export interface WorkspaceDirInfo {
  path: string
  isGitRepo: boolean
  mainRepoPath?: string
}

export const validateRepoRoot = (dir: string): Promise<string> => AppBindings.ValidateRepoRoot(dir)
export const resolveWorkspaceDir = (dir: string): Promise<WorkspaceDirInfo> => AppBindings.ResolveWorkspaceDir(dir)
export const initRepository = (dir: string): Promise<OpResult> => AppBindings.InitRepository(dir)
export const scanWorkspaceRepos = (baseDir: string): Promise<RepoBrief[]> => AppBindings.ScanWorkspaceRepos(baseDir)

export const listWorktrees = (repoPath: string): Promise<WorktreeInfo[]> =>
  AppBindings.ListWorktrees(repoPath)

export const createWorktree = (req: WorktreeCreateRequest): Promise<WorktreeCreateResult> =>
  AppBindings.CreateWorktree(req as any)

export const inspectWorktreeRemoval = (mainRepoPath: string, targetPath: string): Promise<WorktreeStatusSummary> =>
  AppBindings.InspectWorktreeRemoval(mainRepoPath, targetPath)

export const removeWorktree = (req: WorktreeRemoveRequest): Promise<OpResult> =>
  AppBindings.RemoveWorktree(req as any)

export const lockWorktree = (repoPath: string, targetPath: string, reason = ''): Promise<OpResult> =>
  AppBindings.LockWorktree(repoPath, targetPath, reason)

export const unlockWorktree = (repoPath: string, targetPath: string): Promise<OpResult> =>
  AppBindings.UnlockWorktree(repoPath, targetPath)

export const pruneWorktrees = (repoPath: string): Promise<OpResult> =>
  AppBindings.PruneWorktrees(repoPath)

export const pickWorktreeParentDirectory = (defaultDir = ''): Promise<string> =>
  AppBindings.PickWorktreeParentDirectory(defaultDir)

export const getRepoSnapshot = (repoPath: string, filter: GraphFilter): Promise<RepoSnapshot> =>
  AppBindings.GetRepoSnapshot(repoPath, filter as any)

export const getCommitGraphPage = (repoPath: string, filter: GraphFilter): Promise<GraphPageResult> =>
  AppBindings.GetCommitGraphPage(repoPath, filter as any)

export const getCommitFiles = (repoPath: string, hash: string): Promise<ChangedFile[]> =>
  AppBindings.GetCommitFiles(repoPath, hash)

export const getDiff = (
  repoPath: string,
  filePath: string,
  mode: string,
  commitHash: string,
  contextLines?: number
): Promise<FileDiffResult> =>
  typeof contextLines === 'number' && contextLines !== 3
    ? AppBindings.GetDiffWithContext(repoPath, filePath, mode, commitHash, contextLines)
    : AppBindings.GetDiff(repoPath, filePath, mode, commitHash)

export const getFileBlame = (
  repoPath: string,
  filePath: string,
  unsavedContent = '',
  hasUnsaved = false
): Promise<BlameLine[]> => AppBindings.GetFileBlame(repoPath, filePath, unsavedContent, hasUnsaved)

export const getFileHistory = (
  repoPath: string,
  filePath: string,
  limit = 50,
  skip = 0
): Promise<FileHistoryResult> => AppBindings.GetFileHistory(repoPath, filePath, limit, skip)

export const getLineRangeHistory = (
  repoPath: string,
  filePath: string,
  startLine: number,
  endLine: number,
  limit = 30,
  skip = 0
): Promise<FileHistoryResult> =>
  AppBindings.GetLineRangeHistory(repoPath, filePath, startLine, endLine, limit, skip)

export const previewPush = (repoPath: string, remote: string): Promise<PushPreview> =>
  AppBindings.PreviewPush(repoPath, remote)

export const previewMerge = (repoPath: string, sourceBranch: string): Promise<MergePreview> =>
  AppBindings.PreviewMerge(repoPath, sourceBranch)

export const getConflictDetail = (repoPath: string, filePath: string): Promise<ConflictFileDetail> =>
  AppBindings.GetConflictDetail(repoPath, filePath)

export const saveResolvedConflict = (repoPath: string, filePath: string, content: string): Promise<OpResult> =>
  AppBindings.SaveResolvedConflict(repoPath, filePath, content)

export const resolveConflictWithSide = (repoPath: string, filePath: string, side: 'ours' | 'theirs' | 'delete'): Promise<OpResult> =>
  AppBindings.ResolveConflictWithSide(repoPath, filePath, side)

export const stageFiles = (repoPath: string, paths: string[]): Promise<OpResult> =>
  AppBindings.StageFiles(repoPath, paths)

export const unstageFiles = (repoPath: string, paths: string[]): Promise<OpResult> =>
  AppBindings.UnstageFiles(repoPath, paths)

export const discardFiles = (repoPath: string, paths: string[]): Promise<OpResult> =>
  AppBindings.DiscardFiles(repoPath, paths)

export const commitChanges = (repoPath: string, summary: string, description: string, amend: boolean): Promise<OpResult> =>
  AppBindings.Commit(repoPath, summary, description, amend)

export const undoLastCommitSoft = (repoPath: string): Promise<OpResult> =>
  AppBindings.UndoLastCommitSoft(repoPath)

export const checkoutBranch = (repoPath: string, branch: string): Promise<OpResult> =>
  AppBindings.CheckoutBranch(repoPath, branch)

export const createBranch = (repoPath: string, name: string, startPoint: string): Promise<OpResult> =>
  AppBindings.CreateBranch(repoPath, name, startPoint)

export const deleteBranch = (repoPath: string, name: string, force: boolean): Promise<OpResult> =>
  AppBindings.DeleteBranch(repoPath, name, force)

export const renameBranch = (repoPath: string, oldName: string, newName: string): Promise<OpResult> =>
  AppBindings.RenameBranch(repoPath, oldName, newName)

export const rebaseBranch = (repoPath: string, targetBranch: string): Promise<OpResult> =>
  AppBindings.RebaseBranch(repoPath, targetBranch)

export const checkoutRemoteBranch = (repoPath: string, remoteRef: string): Promise<OpResult> =>
  AppBindings.CheckoutRemoteBranch(repoPath, remoteRef)

export const deleteRemoteBranch = (repoPath: string, remoteRef: string): Promise<OpResult> =>
  AppBindings.DeleteRemoteBranch(repoPath, remoteRef)

export const createTag = (repoPath: string, name: string, target: string, message: string): Promise<OpResult> =>
  AppBindings.CreateTag(repoPath, name, target, message)

export const pushTag = (repoPath: string, name: string, remote = ''): Promise<OpResult> =>
  AppBindings.PushTag(repoPath, name, remote)

export const deleteTag = (repoPath: string, name: string, deleteRemote = false, remote = ''): Promise<OpResult> =>
  AppBindings.DeleteTag(repoPath, name, deleteRemote, remote)

export const mergeBranch = (repoPath: string, sourceBranch: string, noFF = false): Promise<OpResult> =>
  AppBindings.MergeBranch(repoPath, sourceBranch, noFF)

export const continueOperation = (repoPath: string, message: string): Promise<OpResult> =>
  AppBindings.ContinueOperation(repoPath, message)

export const abortOperation = (repoPath: string): Promise<OpResult> =>
  AppBindings.AbortOperation(repoPath)

export const fetchRepo = (repoPath: string): Promise<OpResult> =>
  AppBindings.Fetch(repoPath)

export const pullRepo = (repoPath: string, strategy: string): Promise<OpResult> =>
  AppBindings.Pull(repoPath, strategy)

export const pushRepo = (repoPath: string, remote: string, forceWithLease: boolean): Promise<OpResult> =>
  AppBindings.Push(repoPath, remote, forceWithLease)

export const stashPush = (repoPath: string, message: string): Promise<OpResult> =>
  AppBindings.StashPush(repoPath, message)

export const stashPop = (repoPath: string, stashRef: string): Promise<OpResult> =>
  AppBindings.StashPop(repoPath, stashRef)

export const stashApply = (repoPath: string, stashRef: string): Promise<OpResult> =>
  AppBindings.StashApply(repoPath, stashRef)

export const stashDrop = (repoPath: string, stashRef: string): Promise<OpResult> =>
  AppBindings.StashDrop(repoPath, stashRef)

export const getStashFiles = (repoPath: string, stashRef: string): Promise<ChangedFile[]> =>
  AppBindings.GetStashFiles(repoPath, stashRef)

export const cherryPick = (repoPath: string, hash: string): Promise<OpResult> =>
  AppBindings.CherryPick(repoPath, hash)

export const resetToCommit = (repoPath: string, hash: string, mode: 'soft' | 'mixed' | 'hard'): Promise<OpResult> =>
  AppBindings.ResetToCommit(repoPath, hash, mode)

export const revertCommit = (repoPath: string, hash: string): Promise<OpResult> =>
  AppBindings.RevertCommit(repoPath, hash)

export const listDirectory = (repoPath: string, relPath: string, showHidden: boolean): Promise<FileEntry[]> =>
  AppBindings.ListDirectory(repoPath, relPath, showHidden)

export const readTextFile = (repoPath: string, relPath: string): Promise<TextFileContent> =>
  AppBindings.ReadTextFile(repoPath, relPath)

export const writeTextFile = (repoPath: string, relPath: string, content: string): Promise<void> =>
  AppBindings.WriteTextFile(repoPath, relPath, content)

export const createFile = (repoPath: string, parentRelDir: string, name: string): Promise<string> =>
  AppBindings.CreateFile(repoPath, parentRelDir, name)

export const createDirectory = (repoPath: string, parentRelDir: string, name: string): Promise<string> =>
  AppBindings.CreateDirectory(repoPath, parentRelDir, name)

export const renameEntry = (repoPath: string, oldRelPath: string, newName: string): Promise<string> =>
  AppBindings.RenameEntry(repoPath, oldRelPath, newName)

export const deleteEntry = (repoPath: string, relPath: string): Promise<void> =>
  AppBindings.DeleteEntry(repoPath, relPath)

export const copyEntry = (repoPath: string, srcRelPath: string, destDirRelPath: string): Promise<string> =>
  AppBindings.CopyEntry(repoPath, srcRelPath, destDirRelPath)

export const moveEntry = (repoPath: string, srcRelPath: string, destDirRelPath: string): Promise<string> =>
  AppBindings.MoveEntry(repoPath, srcRelPath, destDirRelPath)

export const resolveImportPath = (repoPath: string, fromRelPath: string, specifier: string): Promise<string> =>
  AppBindings.ResolveImportPath(repoPath, fromRelPath, specifier)

export const listImportPathCandidates = (
  repoPath: string,
  fromRelPath: string,
  prefix: string
): Promise<ImportPathCandidate[]> => AppBindings.ListImportPathCandidates(repoPath, fromRelPath, prefix)

export const extractFileExports = (repoPath: string, relPath: string): Promise<ExportedSymbol[]> =>
  AppBindings.ExtractFileExports(repoPath, relPath)

export const searchCodeSymbols = (
  repoPath: string,
  symbol: string,
  currentRelPath: string
): Promise<SymbolSearchResult> => AppBindings.SearchCodeSymbols(repoPath, symbol, currentRelPath)

export const importExternalPaths = (repoPath: string, destDirRelPath: string, absPaths: string[]): Promise<string[]> =>
  AppBindings.ImportExternalPaths(repoPath, destDirRelPath, absPaths)

export const pasteSystemFilesToDir = (repoPath: string, destDirRelPath: string): Promise<string[]> =>
  AppBindings.PasteSystemFilesToDir(repoPath, destDirRelPath)

export const getSystemClipboardChangeCount = (): Promise<string> =>
  AppBindings.GetSystemClipboardChangeCount()

export const pickFilesToImport = (repoPath: string, destDirRelPath: string): Promise<string[]> =>
  AppBindings.PickFilesToImport(repoPath, destDirRelPath)

export const revealInFileManager = (repoPath: string, relPath: string): Promise<void> =>
  AppBindings.RevealInFileManager(repoPath, relPath)

export const readExternalFile = (absPath: string): Promise<TextFileContent> =>
  AppBindings.ReadExternalFile(absPath)

export const saveTextFileDialog = (defaultFilename: string, content: string): Promise<string> =>
  AppBindings.SaveTextFileDialog(defaultFilename, content)

export const saveBase64FileDialog = (defaultFilename: string, base64Data: string): Promise<string> =>
  AppBindings.SaveBase64FileDialog(defaultFilename, base64Data)

export const detectInkscape = (): Promise<InkscapeInfo> =>
  AppBindings.DetectInkscape()

export const convertSvgWithInkscape = (rawSvg: string): Promise<string> =>
  AppBindings.ConvertSvgWithInkscape(rawSvg)

export interface NetworkProbeResult {
  input: string
  mode: 'tcp' | 'ping' | 'invalid' | string
  host: string
  port: number
  resolvedIp: string
  reachable: boolean
  latencyMs: number
  packetLoss: string
  message: string
  detail: string
  checkedAt: number
}

export const probeNetworkTarget = (rawTarget: string, timeoutMs = 3000): Promise<NetworkProbeResult> =>
  AppBindings.ProbeNetworkTarget(rawTarget, timeoutMs)

export const probeNetworkBatch = (targets: string[], timeoutMs = 3000): Promise<NetworkProbeResult[]> =>
  AppBindings.ProbeNetworkBatch(targets, timeoutMs)

export function onNativeFileDrop(handler: (x: number, y: number, paths: string[]) => void): () => void {
  try {
    OnFileDrop(handler, false)
    return () => {
      try {
        OnFileDropOff()
      } catch {
        // Ignore outside Wails runtime
      }
    }
  } catch {
    return () => {}
  }
}

export interface ProjectSearchMatch {
  relPath: string
  line: number
  col: number
  endCol: number
  preview: string
}

export interface ProjectSearchResult {
  matches: ProjectSearchMatch[]
  fileCount: number
  scannedFiles: number
  truncated: boolean
}

export const searchProjectText = (
  repoPath: string,
  query: string,
  caseSensitive = false,
  useRegex = false,
  fileGlob = '',
  maxResults = 300
): Promise<ProjectSearchResult> =>
  AppBindings.SearchProjectText(repoPath, query, caseSensitive, useRegex, fileGlob, maxResults)

export const createTerminal = (repoPath: string, shellId: string, cols: number, rows: number): Promise<SessionInfo> =>
  AppBindings.CreateTerminal(repoPath, shellId, cols, rows)

export const createTerminalInDir = (
  repoPath: string,
  workDir: string,
  title: string,
  shellId: string,
  cols: number,
  rows: number
): Promise<SessionInfo> => AppBindings.CreateTerminalInDir(repoPath, workDir, title, shellId, cols, rows)

export function openExternalUrl(url: string): void {
  try {
    BrowserOpenURL(url)
  } catch {
    if (typeof window !== 'undefined') {
      window.open(url, '_blank', 'noopener,noreferrer')
    }
  }
}

export function onShortcutEvent(eventName: string, handler: () => void): () => void {
  try {
    return EventsOn(eventName, handler)
  } catch {
    return () => {}
  }
}

export const writeTerminal = (sessionId: string, data: string): Promise<void> =>
  AppBindings.WriteTerminal(sessionId, data)

export const resizeTerminal = (sessionId: string, cols: number, rows: number): Promise<void> =>
  AppBindings.ResizeTerminal(sessionId, cols, rows)

export const closeTerminal = (sessionId: string): Promise<void> =>
  AppBindings.CloseTerminal(sessionId)

export const closeRepoTerminals = (repoPath: string): Promise<void> =>
  AppBindings.CloseRepoTerminals(repoPath)

export const listRunningRepos = (): Promise<string[]> =>
  AppBindings.ListRunningRepos()

export const openExternalTerminal = (repoPath: string): Promise<void> =>
  AppBindings.OpenExternalTerminal(repoPath)

export function onTerminalOutput(handler: (ev: TerminalOutputEvent) => void): () => void {
  return EventsOn('terminal:output', handler)
}

export function onTerminalExit(handler: (ev: TerminalExitEvent) => void): () => void {
  return EventsOn('terminal:exit', handler)
}

export function onPushProgress(handler: (ev: PushProgressEvent) => void): () => void {
  return EventsOn('git:push-progress', handler)
}

export function onCloneProgress(handler: (ev: CloneProgressEvent) => void): () => void {
  return EventsOn('git:clone-progress', handler)
}

export interface GitCommandLogEntry {
  id: string
  timestamp: number
  repoPath: string
  command: string
  subcommand: string
  category: 'action' | 'query' | string
  exitCode: number
  success: boolean
  durationMs: number
  stdout: string
  stderr: string
}

export const getGitCommandLogs = (repoPath = ''): Promise<GitCommandLogEntry[]> =>
  AppBindings.GetGitCommandLogs(repoPath)

export const clearGitCommandLogs = (repoPath = ''): Promise<void> =>
  AppBindings.ClearGitCommandLogs(repoPath)

export function onGitCommandLog(handler: (entry: GitCommandLogEntry) => void): () => void {
  try {
    return EventsOn('git:command-log', handler)
  } catch {
    return () => {}
  }
}

export interface OpenFileLocationRequest {
  filePath: string
  line: number
  col: number
}

export const consumePendingOpenFile = (): Promise<OpenFileLocationRequest | null> =>
  AppBindings.ConsumePendingOpenFile()

export const consumePendingOpenFiles = (): Promise<OpenFileLocationRequest[]> =>
  AppBindings.ConsumePendingOpenFiles()

export const isDirectory = (absPath: string): Promise<boolean> =>
  AppBindings.IsDirectory(absPath)

export const getEditorCLIPath = (): Promise<string> => AppBindings.GetEditorCLIPath()

export function onOpenFileLocation(handler: (req: OpenFileLocationRequest) => void): () => void {
  try {
    return EventsOn('app:open-file-location', handler)
  } catch {
    return () => {}
  }
}

export const testAIConnection = (cfg: AIConfig): Promise<AITestResult> =>
  AppBindings.TestAIConnection(cfg as any)

export const aiGenerateCommitMessage = (
  cfg: AIConfig,
  repoPath: string,
  excludePaths: string[]
): Promise<AICommitSuggestion> => AppBindings.AIGenerateCommitMessage(cfg as any, repoPath, excludePaths)

export const aiReviewChanges = (
  cfg: AIConfig,
  repoPath: string,
  excludePaths: string[]
): Promise<AIReviewReport> => AppBindings.AIReviewChanges(cfg as any, repoPath, excludePaths)

export const aiExplainCommit = (cfg: AIConfig, repoPath: string, hash: string): Promise<AICommitExplanation> =>
  AppBindings.AIExplainCommit(cfg as any, repoPath, hash)

export const aiSuggestConflictResolution = (
  cfg: AIConfig,
  req: AIConflictResolveRequest
): Promise<AIConflictSuggestion> => AppBindings.AISuggestConflictResolution(cfg as any, req as any)

export const aiPlanGitAction = (cfg: AIConfig, repoPath: string, userPrompt: string): Promise<AIActionPlan> =>
  AppBindings.AIPlanGitAction(cfg as any, repoPath, userPrompt)

export const aiExecutePlannedCommand = (repoPath: string, args: string[]): Promise<OpResult> =>
  AppBindings.AIExecutePlannedCommand(repoPath, args)

// =========================================================================
// HTTP / HTTPS Packet Capture & Debugging Proxy
// =========================================================================

export type ProxyUpstreamMode = 'auto' | 'direct' | 'http' | 'socks5'
export type ProxyThrottlePreset = 'none' | 'wifi' | '4g' | '3g' | 'custom'
export type ProxyRuleType =
  | 'map_remote'
  | 'map_local'
  | 'mock'
  | 'rewrite_request'
  | 'rewrite_response'
  | 'breakpoint_request'
  | 'breakpoint_response'
export type ProxyMatchType = 'wildcard' | 'regex' | 'contains'

export interface ProxyKeyValue {
  key: string
  value: string
}

export interface ProxyUpstreamConfig {
  mode: ProxyUpstreamMode | string
  address: string
  username?: string
  password?: string
}

export interface ProxyThrottleConfig {
  enabled: boolean
  preset: ProxyThrottlePreset | string
  downlinkKbps: number
  uplinkKbps: number
  latencyMs: number
  jitterMs: number
  matchDomains: string[]
}

export interface ProxyHeaderMod {
  op: 'set' | 'add' | 'remove' | string
  key: string
  value: string
}

export interface ProxyBodyMod {
  mode: 'none' | 'replace_all' | 'regex_replace' | 'string_replace' | string
  find: string
  replace: string
  content: string
}

export interface ProxyRule {
  id: string
  name: string
  enabled: boolean
  type: ProxyRuleType | string
  methods: string[]
  matchType: ProxyMatchType | string
  pattern: string
  targetUrl?: string
  preservePath?: boolean
  localPath?: string
  isDir?: boolean
  mockStatus?: number
  mockHeaders?: ProxyKeyValue[]
  mockBody?: string
  rewriteStatus?: number
  headerMods?: ProxyHeaderMod[]
  queryMods?: ProxyHeaderMod[]
  bodyMod?: ProxyBodyMod
}

export interface ProxyRuleGroup {
  id: string
  name: string
  enabled: boolean
  rules: ProxyRule[]
}

export interface ProxyConfig {
  port: number
  allowLAN: boolean
  systemProxyOnStart: boolean
  httpsDecryptEnabled: boolean
  httpsDecryptMode: 'all_except_blacklist' | 'whitelist_only' | string
  httpsBlacklist: string[]
  httpsWhitelist: string[]
  verifyUpstreamTLS: boolean
  ignoreUpstreamTLSHosts: string[]
  upstream: ProxyUpstreamConfig
  throttle: ProxyThrottleConfig
  breakpointsEnabled: boolean
  breakpointTimeoutSec: number
  maxEntries: number
  maxBodyBytes: number
  appFilterMode: 'all' | 'selected_only' | string
  selectedApps: string[]
  ruleGroups: ProxyRuleGroup[]
}

export interface ProxySkippedRuleInfo {
  ruleName: string
  stage: string
  reason: string
}

export interface ProxyWSFrame {
  id: string
  seq: number
  direction: 'send' | 'recv' | string
  opcode: number
  type: 'text' | 'binary' | 'close' | 'ping' | 'pong' | string
  payload: string
  payloadBase64?: string
  size: number
  truncated: boolean
  timestampMs: number
}

export interface ProxyEntryTiming {
  dnsMs: number
  connectMs: number
  tlsMs: number
  ttfbMs: number
  downloadMs: number
  totalMs: number
}

export interface ProxyEntrySummary {
  id: string
  seq: number
  method: string
  scheme: string
  host: string
  path: string
  url: string
  status: number
  statusText?: string
  contentType: string
  reqSize: number
  resSize: number
  durationMs: number
  startedAt: number
  protocol: string
  isTunnel: boolean
  isWebSocket: boolean
  matchedRules: string[]
  hasError: boolean
  imported: boolean
  clientAddr?: string
  appName?: string
  processPid?: number
  sslPinningSuspected?: boolean
  upstreamTLSError?: boolean
}

export interface ProxyEntryDetail {
  id: string
  seq: number
  method: string
  scheme: string
  host: string
  path: string
  url: string
  mappedUrl?: string
  status: number
  statusText?: string
  contentType: string
  reqSize: number
  resSize: number
  durationMs: number
  startedAt: number
  protocol: string
  isTunnel: boolean
  isWebSocket: boolean
  matchedRules: string[]
  hasError: boolean
  errorMessage?: string
  imported: boolean
  clientAddr?: string
  appName?: string
  processPid?: number
  sslPinningSuspected?: boolean
  upstreamTLSError?: boolean
  queryParams: ProxyKeyValue[]
  reqHeaders: ProxyKeyValue[]
  reqCookies: ProxyKeyValue[]
  reqBody: string
  reqBodyBase64?: string
  reqBodyIsBinary: boolean
  reqBodyTruncated: boolean
  reqContentEncoding?: string
  resHeaders: ProxyKeyValue[]
  resCookies: ProxyKeyValue[]
  resBody: string
  resBodyBase64?: string
  resBodyIsBinary: boolean
  resBodyTruncated: boolean
  bodyTruncated: boolean
  resContentEncoding?: string
  resRawSize: number
  skippedRules: ProxySkippedRuleInfo[]
  wsFrames: ProxyWSFrame[]
  timing: ProxyEntryTiming
  remoteAddr?: string
  upstreamUsed?: string
}

export interface ProxyBreakpointItem {
  id: string
  entryId: string
  stage: 'request' | 'response' | string
  ruleName: string
  method: string
  url: string
  status?: number
  headers: ProxyKeyValue[]
  body: string
  bodyBase64?: string
  isBinary: boolean
  timeoutSec: number
  expiresAt: number
  createdAt: number
}

export interface ProxyBreakpointDecision {
  id: string
  action: 'continue' | 'abort' | string
  method?: string
  url?: string
  status?: number
  headers?: ProxyKeyValue[]
  body?: string
  bodyBase64?: string
  bodyModified?: boolean
  abortStatus?: number
  abortBody?: string
}

export interface ProxyStatus {
  running: boolean
  port: number
  listenAddr: string
  allowLAN: boolean
  systemProxyEnabled: boolean
  upstreamKind: string
  upstreamLabel: string
  pacError?: string
  pendingBreakpoints: number
  totalCaptured: number
  lastError?: string
}

export interface ProxyCertStatus {
  exists: boolean
  trusted: boolean
  certPath: string
  fingerprintSha256: string
  commonName: string
  notAfter: number
  platform: string
  statusMessage?: string
}

export interface ProxyComposeRequest {
  method: string
  url: string
  headers: ProxyKeyValue[]
  body: string
  bodyBase64?: string
  applyRules: boolean
}

export interface ProxyWSFrameEvent {
  entryId: string
  frame: ProxyWSFrame
}

export const proxyConsumeRecoveredNotice = (): Promise<string> =>
  AppBindings.ProxyConsumeRecoveredNotice()

export const proxyGetStatus = (): Promise<ProxyStatus> =>
  AppBindings.ProxyGetStatus()

export const proxyStart = (): Promise<ProxyStatus> =>
  AppBindings.ProxyStart()

export const proxyStop = (): Promise<ProxyStatus> =>
  AppBindings.ProxyStop()

export const proxyGetConfig = (): Promise<ProxyConfig> =>
  AppBindings.ProxyGetConfig()

export const proxySaveConfig = (cfg: ProxyConfig): Promise<void> =>
  AppBindings.ProxySaveConfig(cfg as any)

export const proxyToggleSystemProxy = (enable: boolean): Promise<ProxyStatus> =>
  AppBindings.ProxyToggleSystemProxy(enable)

export const proxyGetCertStatus = (): Promise<ProxyCertStatus> =>
  AppBindings.ProxyGetCertStatus()

export const proxyInstallCert = (): Promise<void> =>
  AppBindings.ProxyInstallCert()

export const proxyExportCert = (): Promise<string> =>
  AppBindings.ProxyExportCert()

export const proxyRegenerateCert = (): Promise<ProxyCertStatus> =>
  AppBindings.ProxyRegenerateCert()

export const proxyGetLanAddresses = (): Promise<string[]> =>
  AppBindings.ProxyGetLanAddresses()

export const proxyListEntries = (): Promise<ProxyEntrySummary[]> =>
  AppBindings.ProxyListEntries()

export const proxyGetEntryDetail = (id: string): Promise<ProxyEntryDetail> =>
  AppBindings.ProxyGetEntryDetail(id)

export const proxyClearEntries = (): Promise<void> =>
  AppBindings.ProxyClearEntries()

export const proxyExportHAR = (ids: string[] = []): Promise<string> =>
  AppBindings.ProxyExportHAR(ids)

export const proxyImportHAR = (): Promise<ProxyEntrySummary[]> =>
  AppBindings.ProxyImportHAR()

export const proxyReplay = (id: string): Promise<ProxyEntryDetail> =>
  AppBindings.ProxyReplay(id)

export const proxySendRequest = (req: ProxyComposeRequest): Promise<ProxyEntryDetail> =>
  AppBindings.ProxySendRequest(req as any)

export const proxyCopyCurl = (id: string): Promise<string> =>
  AppBindings.ProxyCopyCurl(id)

export const proxyGetPendingBreakpoints = (): Promise<ProxyBreakpointItem[]> =>
  AppBindings.ProxyGetPendingBreakpoints()

export const proxyResolveBreakpoint = (dec: ProxyBreakpointDecision): Promise<void> =>
  AppBindings.ProxyResolveBreakpoint(dec as any)

export const proxySaveRuleGroups = (groups: ProxyRuleGroup[]): Promise<void> =>
  AppBindings.ProxySaveRuleGroups(groups as any)

export const proxyUpdateThrottle = (cfg: ProxyThrottleConfig): Promise<void> =>
  AppBindings.ProxyUpdateThrottle(cfg as any)

export const proxyAddHttpsRule = (host: string, listType: 'blacklist' | 'whitelist'): Promise<void> =>
  AppBindings.ProxyAddHttpsRule(host, listType)

export const proxyAddIgnoreTLSHost = (host: string): Promise<void> =>
  AppBindings.ProxyAddIgnoreTLSHost(host)

export const proxyPickLocalFile = (): Promise<string> =>
  AppBindings.ProxyPickLocalFile()

export const proxyPickLocalDir = (): Promise<string> =>
  AppBindings.ProxyPickLocalDir()

export const proxyListRunningApps = (): Promise<string[]> =>
  AppBindings.ProxyListRunningApps()

export const proxyUpdateAppFilter = (mode: string, apps: string[]): Promise<void> =>
  AppBindings.ProxyUpdateAppFilter(mode, apps)

function safeEventsOn<T>(eventName: string, handler: (payload: T) => void): () => void {
  try {
    return EventsOn(eventName, handler)
  } catch {
    return () => {}
  }
}

export function onProxyEntriesBatch(handler: (entries: ProxyEntrySummary[]) => void): () => void {
  return safeEventsOn<ProxyEntrySummary[]>('proxy:entries-batch', handler)
}

export function onProxyStatusChanged(handler: (status: ProxyStatus) => void): () => void {
  return safeEventsOn<ProxyStatus>('proxy:status-changed', handler)
}

export function onProxyBreakpointHit(handler: (item: ProxyBreakpointItem) => void): () => void {
  return safeEventsOn<ProxyBreakpointItem>('proxy:breakpoint-hit', handler)
}

export function onProxyBreakpointResolved(handler: (id: string) => void): () => void {
  return safeEventsOn<string>('proxy:breakpoint-resolved', handler)
}

export function onProxyWSFrame(handler: (ev: ProxyWSFrameEvent) => void): () => void {
  return safeEventsOn<ProxyWSFrameEvent>('proxy:ws-frame', handler)
}

export function onProxySysProxyRecovered(handler: (message: string) => void): () => void {
  return safeEventsOn<string>('proxy:sysproxy-recovered', handler)
}
