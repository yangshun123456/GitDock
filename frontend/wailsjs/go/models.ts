export namespace ai {
	
	export class PlannedGitCommand {
	    args: string[];
	    displayCmd: string;
	    explanation: string;
	    riskLevel: string;
	
	    static createFrom(source: any = {}) {
	        return new PlannedGitCommand(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.args = source["args"];
	        this.displayCmd = source["displayCmd"];
	        this.explanation = source["explanation"];
	        this.riskLevel = source["riskLevel"];
	    }
	}
	export class ActionPlan {
	    answer: string;
	    readOnly: boolean;
	    commands: PlannedGitCommand[];
	
	    static createFrom(source: any = {}) {
	        return new ActionPlan(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.answer = source["answer"];
	        this.readOnly = source["readOnly"];
	        this.commands = this.convertValues(source["commands"], PlannedGitCommand);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class CommitExplanation {
	    hash: string;
	    summary: string;
	    highlights: string[];
	    impactModules: string[];
	    risks: string[];
	
	    static createFrom(source: any = {}) {
	        return new CommitExplanation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hash = source["hash"];
	        this.summary = source["summary"];
	        this.highlights = source["highlights"];
	        this.impactModules = source["impactModules"];
	        this.risks = source["risks"];
	    }
	}
	export class CommitSuggestion {
	    summary: string;
	    description: string;
	    sourceMode: string;
	
	    static createFrom(source: any = {}) {
	        return new CommitSuggestion(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.summary = source["summary"];
	        this.description = source["description"];
	        this.sourceMode = source["sourceMode"];
	    }
	}
	export class ConflictResolveRequest {
	    filePath: string;
	    oursLabel: string;
	    theirsLabel: string;
	    baseCode: string;
	    oursCode: string;
	    theirsCode: string;
	    contextHint: string;
	
	    static createFrom(source: any = {}) {
	        return new ConflictResolveRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.filePath = source["filePath"];
	        this.oursLabel = source["oursLabel"];
	        this.theirsLabel = source["theirsLabel"];
	        this.baseCode = source["baseCode"];
	        this.oursCode = source["oursCode"];
	        this.theirsCode = source["theirsCode"];
	        this.contextHint = source["contextHint"];
	    }
	}
	export class ConflictSuggestion {
	    resolvedCode: string;
	    explanation: string;
	    strategy: string;
	
	    static createFrom(source: any = {}) {
	        return new ConflictSuggestion(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.resolvedCode = source["resolvedCode"];
	        this.explanation = source["explanation"];
	        this.strategy = source["strategy"];
	    }
	}
	
	export class ReviewIssue {
	    severity: string;
	    file: string;
	    title: string;
	    detail: string;
	    suggestion: string;
	
	    static createFrom(source: any = {}) {
	        return new ReviewIssue(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.severity = source["severity"];
	        this.file = source["file"];
	        this.title = source["title"];
	        this.detail = source["detail"];
	        this.suggestion = source["suggestion"];
	    }
	}
	export class ReviewReport {
	    overallRisk: string;
	    summary: string;
	    sourceMode: string;
	    issues: ReviewIssue[];
	
	    static createFrom(source: any = {}) {
	        return new ReviewReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.overallRisk = source["overallRisk"];
	        this.summary = source["summary"];
	        this.sourceMode = source["sourceMode"];
	        this.issues = this.convertValues(source["issues"], ReviewIssue);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class TestResult {
	    ok: boolean;
	    protocol: string;
	    model: string;
	    latencyMs: number;
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new TestResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.protocol = source["protocol"];
	        this.model = source["model"];
	        this.latencyMs = source["latencyMs"];
	        this.message = source["message"];
	    }
	}

}

export namespace fs {
	
	export class ExportedSymbol {
	    name: string;
	    kind: string;
	    detail: string;
	    line: number;
	    col: number;
	
	    static createFrom(source: any = {}) {
	        return new ExportedSymbol(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.kind = source["kind"];
	        this.detail = source["detail"];
	        this.line = source["line"];
	        this.col = source["col"];
	    }
	}
	export class FileEntry {
	    name: string;
	    relPath: string;
	    isDir: boolean;
	    size: number;
	
	    static createFrom(source: any = {}) {
	        return new FileEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.relPath = source["relPath"];
	        this.isDir = source["isDir"];
	        this.size = source["size"];
	    }
	}
	export class ImportPathCandidate {
	    label: string;
	    insertText: string;
	    relPath: string;
	    isDir: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ImportPathCandidate(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.label = source["label"];
	        this.insertText = source["insertText"];
	        this.relPath = source["relPath"];
	        this.isDir = source["isDir"];
	    }
	}
	export class InkscapeInfo {
	    available: boolean;
	    path: string;
	    version: string;
	
	    static createFrom(source: any = {}) {
	        return new InkscapeInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.available = source["available"];
	        this.path = source["path"];
	        this.version = source["version"];
	    }
	}
	export class ProjectSearchMatch {
	    relPath: string;
	    line: number;
	    col: number;
	    endCol: number;
	    preview: string;
	
	    static createFrom(source: any = {}) {
	        return new ProjectSearchMatch(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.relPath = source["relPath"];
	        this.line = source["line"];
	        this.col = source["col"];
	        this.endCol = source["endCol"];
	        this.preview = source["preview"];
	    }
	}
	export class ProjectSearchResult {
	    matches: ProjectSearchMatch[];
	    fileCount: number;
	    scannedFiles: number;
	    truncated: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ProjectSearchResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.matches = this.convertValues(source["matches"], ProjectSearchMatch);
	        this.fileCount = source["fileCount"];
	        this.scannedFiles = source["scannedFiles"];
	        this.truncated = source["truncated"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SymbolLocation {
	    relPath: string;
	    line: number;
	    col: number;
	    endCol: number;
	    preview: string;
	    kind: string;
	
	    static createFrom(source: any = {}) {
	        return new SymbolLocation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.relPath = source["relPath"];
	        this.line = source["line"];
	        this.col = source["col"];
	        this.endCol = source["endCol"];
	        this.preview = source["preview"];
	        this.kind = source["kind"];
	    }
	}
	export class SymbolSearchResult {
	    definitions: SymbolLocation[];
	    references: SymbolLocation[];
	    truncated: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SymbolSearchResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.definitions = this.convertValues(source["definitions"], SymbolLocation);
	        this.references = this.convertValues(source["references"], SymbolLocation);
	        this.truncated = source["truncated"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class TextFileContent {
	    relPath: string;
	    content: string;
	    size: number;
	    tooLarge: boolean;
	    isBinary: boolean;
	    isImage: boolean;
	    mimeType: string;
	    dataUrl: string;
	
	    static createFrom(source: any = {}) {
	        return new TextFileContent(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.relPath = source["relPath"];
	        this.content = source["content"];
	        this.size = source["size"];
	        this.tooLarge = source["tooLarge"];
	        this.isBinary = source["isBinary"];
	        this.isImage = source["isImage"];
	        this.mimeType = source["mimeType"];
	        this.dataUrl = source["dataUrl"];
	    }
	}

}

export namespace git {
	
	export class BranchInfo {
	    name: string;
	    fullName: string;
	    isCurrent: boolean;
	    isRemote: boolean;
	    remote: string;
	    upstream: string;
	    ahead: number;
	    behind: number;
	    hash: string;
	
	    static createFrom(source: any = {}) {
	        return new BranchInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.fullName = source["fullName"];
	        this.isCurrent = source["isCurrent"];
	        this.isRemote = source["isRemote"];
	        this.remote = source["remote"];
	        this.upstream = source["upstream"];
	        this.ahead = source["ahead"];
	        this.behind = source["behind"];
	        this.hash = source["hash"];
	    }
	}
	export class ChangedFile {
	    path: string;
	    oldPath: string;
	    status: string;
	    staged: boolean;
	    unstaged: boolean;
	    conflicted: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ChangedFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.oldPath = source["oldPath"];
	        this.status = source["status"];
	        this.staged = source["staged"];
	        this.unstaged = source["unstaged"];
	        this.conflicted = source["conflicted"];
	    }
	}
	export class CloneResult {
	    success: boolean;
	    code: string;
	    message: string;
	    repoPath: string;
	    stdout: string;
	    stderr: string;
	
	    static createFrom(source: any = {}) {
	        return new CloneResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.code = source["code"];
	        this.message = source["message"];
	        this.repoPath = source["repoPath"];
	        this.stdout = source["stdout"];
	        this.stderr = source["stderr"];
	    }
	}
	export class CommandLogEntry {
	    id: string;
	    timestamp: number;
	    repoPath: string;
	    command: string;
	    subcommand: string;
	    category: string;
	    exitCode: number;
	    success: boolean;
	    durationMs: number;
	    stdout: string;
	    stderr: string;
	
	    static createFrom(source: any = {}) {
	        return new CommandLogEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.timestamp = source["timestamp"];
	        this.repoPath = source["repoPath"];
	        this.command = source["command"];
	        this.subcommand = source["subcommand"];
	        this.category = source["category"];
	        this.exitCode = source["exitCode"];
	        this.success = source["success"];
	        this.durationMs = source["durationMs"];
	        this.stdout = source["stdout"];
	        this.stderr = source["stderr"];
	    }
	}
	export class RefBadge {
	    name: string;
	    fullName: string;
	    kind: string;
	
	    static createFrom(source: any = {}) {
	        return new RefBadge(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.fullName = source["fullName"];
	        this.kind = source["kind"];
	    }
	}
	export class CommitNode {
	    hash: string;
	    shortHash: string;
	    parents: string[];
	    author: string;
	    email: string;
	    timestamp: number;
	    relativeTime: string;
	    subject: string;
	    body: string;
	    refs: RefBadge[];
	
	    static createFrom(source: any = {}) {
	        return new CommitNode(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hash = source["hash"];
	        this.shortHash = source["shortHash"];
	        this.parents = source["parents"];
	        this.author = source["author"];
	        this.email = source["email"];
	        this.timestamp = source["timestamp"];
	        this.relativeTime = source["relativeTime"];
	        this.subject = source["subject"];
	        this.body = source["body"];
	        this.refs = this.convertValues(source["refs"], RefBadge);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ConflictFileDetail {
	    path: string;
	    kind: string;
	    baseContent: string;
	    oursContent: string;
	    theirsContent: string;
	    workContent: string;
	    oursExists: boolean;
	    theirsExists: boolean;
	    oursLabel: string;
	    theirsLabel: string;
	    isBinary: boolean;
	    tooLarge: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ConflictFileDetail(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.kind = source["kind"];
	        this.baseContent = source["baseContent"];
	        this.oursContent = source["oursContent"];
	        this.theirsContent = source["theirsContent"];
	        this.workContent = source["workContent"];
	        this.oursExists = source["oursExists"];
	        this.theirsExists = source["theirsExists"];
	        this.oursLabel = source["oursLabel"];
	        this.theirsLabel = source["theirsLabel"];
	        this.isBinary = source["isBinary"];
	        this.tooLarge = source["tooLarge"];
	    }
	}
	export class DiffLine {
	    oldLine: number;
	    newLine: number;
	    type: string;
	    content: string;
	
	    static createFrom(source: any = {}) {
	        return new DiffLine(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.oldLine = source["oldLine"];
	        this.newLine = source["newLine"];
	        this.type = source["type"];
	        this.content = source["content"];
	    }
	}
	export class DiffHunk {
	    header: string;
	    lines: DiffLine[];
	
	    static createFrom(source: any = {}) {
	        return new DiffHunk(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.header = source["header"];
	        this.lines = this.convertValues(source["lines"], DiffLine);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class FileDiffResult {
	    path: string;
	    oldPath: string;
	    status: string;
	    isBinary: boolean;
	    tooLarge: boolean;
	    hunks: DiffHunk[];
	
	    static createFrom(source: any = {}) {
	        return new FileDiffResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.oldPath = source["oldPath"];
	        this.status = source["status"];
	        this.isBinary = source["isBinary"];
	        this.tooLarge = source["tooLarge"];
	        this.hunks = this.convertValues(source["hunks"], DiffHunk);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class GraphFilter {
	    refs: string[];
	    authors: string[];
	    query: string;
	    limit: number;
	    skip: number;
	
	    static createFrom(source: any = {}) {
	        return new GraphFilter(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.refs = source["refs"];
	        this.authors = source["authors"];
	        this.query = source["query"];
	        this.limit = source["limit"];
	        this.skip = source["skip"];
	    }
	}
	export class GraphPageResult {
	    commits: CommitNode[];
	    hasMore: boolean;
	
	    static createFrom(source: any = {}) {
	        return new GraphPageResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.commits = this.convertValues(source["commits"], CommitNode);
	        this.hasMore = source["hasMore"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PreviewCommit {
	    hash: string;
	    shortHash: string;
	    subject: string;
	    author: string;
	    relativeTime: string;
	
	    static createFrom(source: any = {}) {
	        return new PreviewCommit(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hash = source["hash"];
	        this.shortHash = source["shortHash"];
	        this.subject = source["subject"];
	        this.author = source["author"];
	        this.relativeTime = source["relativeTime"];
	    }
	}
	export class MergePreview {
	    sourceBranch: string;
	    targetBranch: string;
	    command: string;
	    isFastForward: boolean;
	    alreadyMerged: boolean;
	    totalCommits: number;
	    commits: PreviewCommit[];
	    files: ChangedFile[];
	    warning: string;
	    blockedReason: string;
	
	    static createFrom(source: any = {}) {
	        return new MergePreview(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sourceBranch = source["sourceBranch"];
	        this.targetBranch = source["targetBranch"];
	        this.command = source["command"];
	        this.isFastForward = source["isFastForward"];
	        this.alreadyMerged = source["alreadyMerged"];
	        this.totalCommits = source["totalCommits"];
	        this.commits = this.convertValues(source["commits"], PreviewCommit);
	        this.files = this.convertValues(source["files"], ChangedFile);
	        this.warning = source["warning"];
	        this.blockedReason = source["blockedReason"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class OpResult {
	    success: boolean;
	    code: string;
	    message: string;
	    stdout: string;
	    stderr: string;
	
	    static createFrom(source: any = {}) {
	        return new OpResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.code = source["code"];
	        this.message = source["message"];
	        this.stdout = source["stdout"];
	        this.stderr = source["stderr"];
	    }
	}
	
	export class PushPreview {
	    currentBranch: string;
	    targetRemote: string;
	    targetRef: string;
	    command: string;
	    isNewUpstream: boolean;
	    behindCount: number;
	    totalCommits: number;
	    commits: PreviewCommit[];
	    files: ChangedFile[];
	    remotes: string[];
	    warning: string;
	    blockedReason: string;
	
	    static createFrom(source: any = {}) {
	        return new PushPreview(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.currentBranch = source["currentBranch"];
	        this.targetRemote = source["targetRemote"];
	        this.targetRef = source["targetRef"];
	        this.command = source["command"];
	        this.isNewUpstream = source["isNewUpstream"];
	        this.behindCount = source["behindCount"];
	        this.totalCommits = source["totalCommits"];
	        this.commits = this.convertValues(source["commits"], PreviewCommit);
	        this.files = this.convertValues(source["files"], ChangedFile);
	        this.remotes = source["remotes"];
	        this.warning = source["warning"];
	        this.blockedReason = source["blockedReason"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class RepoBrief {
	    name: string;
	    path: string;
	
	    static createFrom(source: any = {}) {
	        return new RepoBrief(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.path = source["path"];
	    }
	}
	export class StashEntry {
	    ref: string;
	    hash: string;
	    message: string;
	    time: string;
	    date: string;
	
	    static createFrom(source: any = {}) {
	        return new StashEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ref = source["ref"];
	        this.hash = source["hash"];
	        this.message = source["message"];
	        this.time = source["time"];
	        this.date = source["date"];
	    }
	}
	export class RepoState {
	    mode: string;
	    conflictFiles: string[];
	    pendingMessage: string;
	
	    static createFrom(source: any = {}) {
	        return new RepoState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.conflictFiles = source["conflictFiles"];
	        this.pendingMessage = source["pendingMessage"];
	    }
	}
	export class RepoSnapshot {
	    repoPath: string;
	    repoName: string;
	    currentBranch: string;
	    isDetached: boolean;
	    isEmpty: boolean;
	    upstream: string;
	    ahead: number;
	    behind: number;
	    remotes: string[];
	    state: RepoState;
	    localBranches: BranchInfo[];
	    remoteBranches: BranchInfo[];
	    stashes: StashEntry[];
	    tags: string[];
	    authors: string[];
	    changes: ChangedFile[];
	    graph: GraphPageResult;
	
	    static createFrom(source: any = {}) {
	        return new RepoSnapshot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.repoPath = source["repoPath"];
	        this.repoName = source["repoName"];
	        this.currentBranch = source["currentBranch"];
	        this.isDetached = source["isDetached"];
	        this.isEmpty = source["isEmpty"];
	        this.upstream = source["upstream"];
	        this.ahead = source["ahead"];
	        this.behind = source["behind"];
	        this.remotes = source["remotes"];
	        this.state = this.convertValues(source["state"], RepoState);
	        this.localBranches = this.convertValues(source["localBranches"], BranchInfo);
	        this.remoteBranches = this.convertValues(source["remoteBranches"], BranchInfo);
	        this.stashes = this.convertValues(source["stashes"], StashEntry);
	        this.tags = source["tags"];
	        this.authors = source["authors"];
	        this.changes = this.convertValues(source["changes"], ChangedFile);
	        this.graph = this.convertValues(source["graph"], GraphPageResult);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	

}

export namespace ipc {
	
	export class OpenFileRequest {
	    filePath: string;
	    line: number;
	    col: number;
	
	    static createFrom(source: any = {}) {
	        return new OpenFileRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.filePath = source["filePath"];
	        this.line = source["line"];
	        this.col = source["col"];
	    }
	}

}

export namespace main {
	
	export class EnvInfo {
	    os: string;
	    gitVersion: string;
	    gitError: string;
	    defaultScanDir: string;
	    shells: terminal.ShellOption[];
	
	    static createFrom(source: any = {}) {
	        return new EnvInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.os = source["os"];
	        this.gitVersion = source["gitVersion"];
	        this.gitError = source["gitError"];
	        this.defaultScanDir = source["defaultScanDir"];
	        this.shells = this.convertValues(source["shells"], terminal.ShellOption);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace netprobe {
	
	export class ProbeResult {
	    input: string;
	    mode: string;
	    host: string;
	    port: number;
	    resolvedIp: string;
	    reachable: boolean;
	    latencyMs: number;
	    packetLoss: string;
	    message: string;
	    detail: string;
	    checkedAt: number;
	
	    static createFrom(source: any = {}) {
	        return new ProbeResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.input = source["input"];
	        this.mode = source["mode"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.resolvedIp = source["resolvedIp"];
	        this.reachable = source["reachable"];
	        this.latencyMs = source["latencyMs"];
	        this.packetLoss = source["packetLoss"];
	        this.message = source["message"];
	        this.detail = source["detail"];
	        this.checkedAt = source["checkedAt"];
	    }
	}

}

export namespace state {
	
	export class AIConfig {
	    protocol: string;
	    provider: string;
	    baseUrl: string;
	    apiKey: string;
	    model: string;
	    commitStyle: string;
	
	    static createFrom(source: any = {}) {
	        return new AIConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.protocol = source["protocol"];
	        this.provider = source["provider"];
	        this.baseUrl = source["baseUrl"];
	        this.apiKey = source["apiKey"];
	        this.model = source["model"];
	        this.commitStyle = source["commitStyle"];
	    }
	}
	export class AppState {
	    openRepos: string[];
	    activeRepo: string;
	    theme: string;
	    defaultScanDir: string;
	    uiFontSize: number;
	    codeFontSize: number;
	    leftSidebarWidth: number;
	    rightPanelWidth: number;
	    defaultPullStrategy: string;
	    neverCommitFiles: Record<string, Array<string>>;
	    ai: AIConfig;
	
	    static createFrom(source: any = {}) {
	        return new AppState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.openRepos = source["openRepos"];
	        this.activeRepo = source["activeRepo"];
	        this.theme = source["theme"];
	        this.defaultScanDir = source["defaultScanDir"];
	        this.uiFontSize = source["uiFontSize"];
	        this.codeFontSize = source["codeFontSize"];
	        this.leftSidebarWidth = source["leftSidebarWidth"];
	        this.rightPanelWidth = source["rightPanelWidth"];
	        this.defaultPullStrategy = source["defaultPullStrategy"];
	        this.neverCommitFiles = source["neverCommitFiles"];
	        this.ai = this.convertValues(source["ai"], AIConfig);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace terminal {
	
	export class SessionInfo {
	    sessionId: string;
	    repoPath: string;
	    title: string;
	    shellName: string;
	    running: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SessionInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sessionId = source["sessionId"];
	        this.repoPath = source["repoPath"];
	        this.title = source["title"];
	        this.shellName = source["shellName"];
	        this.running = source["running"];
	    }
	}
	export class ShellOption {
	    id: string;
	    name: string;
	    path: string;
	
	    static createFrom(source: any = {}) {
	        return new ShellOption(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.path = source["path"];
	    }
	}

}

