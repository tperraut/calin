use std::io::{BufRead, Write};

use calin_proto::*;

fn answer<T: serde::Serialize + serde::de::DeserializeOwned>(
    input: &str,
) -> serde_json::Result<String> {
    serde_json::to_string(&serde_json::from_slice::<T>(input.as_bytes())?)
}

macro_rules! answer_as {
    ($name:expr, $input:expr, $($type:ident)*) => {
        match $name {
            $(stringify!($type) => answer::<$type>($input),)*
            other => panic!("{other} is not listed in this example"),
        }
    };
}

fn main() -> Result<(), Box<dyn std::error::Error>> {
    let mut out = std::io::stdout().lock();
    for line in std::io::stdin().lock().lines() {
        let (name, input): (String, String) = serde_json::from_str(&line?)?;
        #[rustfmt::skip]
        let answered = answer_as!(name.as_str(), &input,
            ActiveTime AddedRepos AddReposRequest Agent AgentActivity AgentKind AgentMessage
            AgentStatus AnswerQuestionRequest ApiError Artifact ArtifactKind Attachment
            AttachRepoRequest Attention AuthModeKind AuthSessionInfo Automation
            AutomationOutcome AutomationRequest AutomationRun AutomationSession
            AutomationTrigger BrowserKey BrowserStatus CatalogEntry CatalogFile
            CatalogKind CatalogSource ChangedFile ChangedPath ChangeStatus CheckState
            ChoiceColor CiCheck CiRun CleanEnd CleanOutcome CleanupItem CleanupMerged
            CleanupOtherBranch CleanupOutcome CleanupPlan CleanupRequest CleanupResult
            CleanupScope CleanupSkip CleanupTarget ClientMsg CommentRequest CompactionAction
            CompactionContext ConfirmAction Confirmation ContextCategory ContextDetail
            ContextKind ConversationSnapshot CreatedDeviceToken CreateDeviceTokenRequest
            CreateSessionRequest CronPreview DecisionSource DefaultBranchRequest DeviceTokenInfo EdgeKind Effort
            EntryKind Event EventBody Fallback FileContent FileDiff FileOp FolderEntry
            FolderListing FolderRequest FolderScan FoundRepo FromIssue GcloudLogin
            GcloudLoginCodeRequest GcloudLoginState GcloudStatus GithubLimit Graph GraphEdge
            GraphNode Health HomeCommit HomePull HomePullKind HomePullOutcome HomeSetup
            HomeSetupPlan HomeStatus IdleChoice IdleMode IdleOffer IdleResumeReason
            ImpactReport ImpactRequest InputWait Issue IssueChoice IssueDetail IssueRef
            IssueReference IssueSprint IssueState IssueStateReason IssueStateRequest
            Item ItemContent ItemDelta ItemStatus LimitWindow LinkedIssue LinkedSession
            LinkOrigin Me MergeMethod MergeRequest MessageKind ModelInfo NodeKind NodePhase
            NodeRunState OutputBound OutputBoundKind PairBrowserRequest PairedBrowserInfo
            PairedWith PairingCode PermissionDecision PermissionMode PermissionRequest
            PlanEntry PlanStatus PrivateListener PrivateNetworkStatus ProjectBoard
            ProjectItem ProjectMoveRequest ProjectProblem ProjectProblemKind ProjectStatus
            ProjectView PromptFor PublicHealth PullRequest PullRequestBrief PullRequestDetail
            PullRequestDiff PullRequestFileDiff PullRequestPreset PullRequestSessionRequest
            PullRequestState PushKey PushKind PushPayload PushPreferences PushSubscriptionInfo
            PushSubscriptionRequest Question RegisterRepoRequest RemoveWorktreesRequest
            RemoveWorktreesResult RenameSessionRequest Repo RepoChanges RepoCommandKey
            RepoCommands RepoCommandsSaved RepoMode RepoProblem RepoProposal RepoSet
            ResolvePermissionRequest ResumeRequest ReviewerRequest ReviewState ReviewThread
            Role RolePrompt RunAutomationRequest RunnerInfo RunnerLimits RunnerModel RunningTool
            RunState SavedWorkflow SaveWorkflowRequest SendCiRequest SendMessageRequest SentCi
            ServerMsg Session SessionDetail SessionRepo SessionRepoSummary SessionStatus
            SessionUsage SetEffortRequest SetEnabledRequest SetModelRequest Settings
            SetTodoRequest ShipRequest SizeUnit SpanKind StartGcloudLoginRequest Step StepState
            StepTodo SystemMemory TaskMetrics TaskPreferences TaskStep TaskTodo TaskUsage
            TeamMember TermClientMsg TermServerMsg Timeline TimelineArrow TimelineLane
            TimelineSpan ToolKind TreeEntry Usage UsageAgent UsageAnalytics UsageBucket
            UsageBy UsageGroup UsageOption UsageOptions UsagePoint UsageRole UsageRow
            UsageSeries UsageSeriesKey UsageSession UsageTotals WaitedOn WithdrawnMessage
            WorkComment WorkflowCheck WorkflowCheckRequest WorkflowEdge WorkflowGraph
            WorkflowInfo WorkflowNodeInfo WorkflowNodeRun WorkflowPort WorkflowProblem
            WorkflowRun WorkflowSource WorkflowStatus WorkIssue WorkIssues WorkKind WorkLink
            WorkPullRequest WorkPullRequests WorkRef WorkReview WorkReviewState WorkRuns
            WorktreeInfo WorktreeRef WorktreeRefusal WorktreeRetention WriteFileRequest
        );
        let (output, error) = match answered {
            Ok(output) => (Some(output), None),
            Err(error) => (None, Some(error.to_string())),
        };
        let answer = serde_json::to_string(&(name, input, output, error))?;
        writeln!(out, "{answer}")?;
    }
    Ok(())
}
