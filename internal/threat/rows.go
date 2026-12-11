package threat

// rows is the matrix. Read it as a story: a document arrives, it names a
// program, the program is found on this machine, an archive is unpacked, a
// process runs, an API is served, a link is clicked, two instances race, a
// machine crashes, a release ships.
//
// Every Evidence entry names a test that exists. [Check] proves that, so a
// renamed or deleted test fails the build rather than leaving a row asserting
// something nothing checks any more.
var rows = []Row{
	// --- a document arrives ------------------------------------------------
	{
		ID: "T01", Category: CatDocument,
		Title:  "A profile document tries to be a command rather than describe one",
		Asset:  "the user's machine",
		Vector: "A shared tool or engine profile whose argument values carry shell metacharacters, a semicolon and a second command, or a placeholder that never resolves and is passed through empty.",
		Mitigation: "There is no shell anywhere in the executor. A document declares an executable and an argument list, and every value reaches argv as one literal element. " +
			"A value that is not its declared type, and a placeholder nothing filled, are refused before anything starts.",
		Evidence: []Evidence{
			{"internal/profile", "TestMaliciousFixturesAreRefusedWithAnActionableMessage"},
			{"internal/profile", "TestValidationReportsEveryFaultAtOnce"},
			{"internal/job", "TestAnInjectionPayloadIsOneLiteralArgvElementAndNeverRuns"},
			{"internal/job", "TestAnUnresolvedPlaceholderIsRefusedRatherThanPassedThrough"},
		},
	},
	{
		ID: "T02", Category: CatDocument,
		Title:      "An update to a granted profile quietly asks for more than was granted",
		Asset:      "the permission the user actually reviewed",
		Vector:     "A community profile is granted at version 1.0. Version 1.1 adds a capability, or 1.0 is republished with different contents under the same version.",
		Mitigation: "A grant is against a document's digest. An update that widens capabilities is an escalation, named in a diff and re-reviewed; a version whose bytes changed is refused outright rather than treated as an update — including one that asks for strictly LESS, because a permission-set comparison is not a check on the bytes anybody read.",
		Evidence: []Evidence{
			{"internal/profile", "TestCapabilityEscalationIsRefusedAndTheDiffNamesIt"},
			{"internal/profile", "TestRepublishingAVersionIsRefusedRatherThanTreatedAsAnUpdate"},
			{"internal/publish", "TestAnUpdateThatAsksForMoreIsReportedAsAnEscalation"},
			{"internal/publish", "TestAVersionThatMovedIsRefusedRatherThanTreatedAsAnUpdate"},
			{"internal/approval", "TestAChangedDocumentInvalidatesTheGrantEvenWhenItAsksForLess"},
			{"internal/cli", "TestAToolProfileSomebodyWroteIsApprovedRunAndWithdrawnFromTheCommandLine"},
		},
	},
	{
		ID: "T03", Category: CatDocument,
		Title:      "Publishing a profile discloses a path, an address or a credential",
		Asset:      "the publisher's own machine and account",
		Vector:     "A user shares the profile they have been using. It carries /home/them, a LAN address, or an option value they pasted a token into.",
		Mitigation: "Export validates and canonicalizes, and canonicalization runs the portability check. A document naming an absolute path, a home directory, a network address or anything credential-shaped cannot be PREVIEWED, let alone published. There is one function that produces publishable bytes.",
		Evidence: []Evidence{
			{"internal/profile", "TestCheckPortableRefusesWhatIsTrueOnOneMachineOnly"},
			{"internal/profile", "TestExportRefusesAnUnportableDocument"},
			{"internal/publish", "TestNothingLocalCanReachAPreview"},
			{"internal/publish", "TestABindingsOwnValuesCannotBePublished"},
			{"internal/binding", "TestATokenCannotEnterAPortableProfile"},
		},
	},
	{
		ID: "T04", Category: CatDocument,
		Title:      "A deployment hands out a trust state this machine never checked",
		Asset:      "the review step before anything unfamiliar runs",
		Vector:     "An AUB deployment marks a community profile `verified` or `builtin`. A client that adopted that word would run an unreviewed document.",
		Mitigation: "An installed profile is `community`, always. `builtin` is the one state authorized with no grant, and it means this build shipped the bytes. The deployment's own badge is carried and shown as information, never as authorization.",
		Evidence: []Evidence{
			{"internal/publish", "TestADeploymentCannotHandOutTrustThisMachineDidNotCheck"},
			{"internal/profile", "TestLocalIsNotTreatedAsVouchedFor"},
			{"internal/profile", "TestBuiltinIsAuthorizedByHavingBeenInstalled"},
			{"internal/publish", "TestNothingIsWrittenWithoutAnApproval"},
		},
	},

	{
		ID: "T50", Category: CatDocument,
		Title:      "One approval surface is weaker than another, or approves something nobody read",
		Asset:      "the review step, on whichever surface the user happens to be on",
		Vector:     "A grant can be recorded from the page and from the command line. Two implementations drift: one requires the digest of the document that was displayed and the other takes whatever is on disk when the request arrives, so the weaker one approves bytes that changed between the review and the decision.",
		Mitigation: "There is one writer of a grant. internal/approval.Service is held by the local API, by `companion toolchain grant` and by the approval half of `engine bind` and the bind route, and it refuses an empty digest and a digest that is not the document on this machine — before writing anything, including the binding. Reviewing is a separate call that writes nothing, so `toolchain grant` with no decision prints the report and exits 2 rather than approving.",
		Evidence: []Evidence{
			{"internal/approval", "TestAnApprovalNamesTheExactDocumentItApproves"},
			{"internal/approval", "TestImportingAndBindingGrantNothing"},
			{"internal/approval", "TestApprovingAPipelineGrantsNothingToTheToolsItRuns"},
			{"internal/cli", "TestTheCommandLineAndThePageRecordTheSameApproval"},
			{"internal/cli", "TestBothSurfacesRefuseTheSameApprovals"},
			{"internal/cli", "TestBindingThroughTheAPIGrantsNothingAndItsApprovalNamesTheDocument"},
		},
	},

	// --- the program is found, never downloaded ------------------------------
	{
		ID: "T05", Category: CatSupply,
		Title:      "Something makes the Companion fetch a program and run it",
		Asset:      "every executable this machine runs",
		Vector:     "A profile that still lists a `managed_download` route, a command that used to install a toolchain, a downloaded profile or a page naming a URL, or a future change that adds a download path back. Each would put this program in the position of deciding what bytes land on somebody's disk.",
		Mitigation: "Only the two toolchains Auto-Pigeon maintains are ever downloaded (operator, 2026-10-28; ADR-0010), by internal/managedtools alone, from repositories, tag families and hosts compiled into it: no profile, binding, config file or page can add a source, and a release build has no override (the loopback seam is test-only and refuses every other host). The packages that find programs still import no HTTP client; a legacy `managed_download` route is read and refused; `managed_official` is a binding's mode that no document can declare. Installing is not running: the version check and every build go through the executor and its approvals.",
		Evidence: []Evidence{
			{"internal/acquire", "TestNothingThatFindsAProgramCanDownloadOne"},
			{"internal/acquire", "TestAManagedDownloadRouteIsRefusedWithTheWayAround"},
			{"internal/cli", "TestAcquireDownloadCommandsAreGoneAndSaySo"},
			{"internal/cli", "TestConverterInstallSaysNothingDownloadsIt"},
			{"internal/managedtools", "TestTheAllowlistIsExactlyTheTwoOfficialRepositories"},
			{"internal/managedtools", "TestTheProductionSourceGoesOnlyToGitHubReleaseHostsOverHTTPS"},
			{"internal/managedtools", "TestALoopbackSourceRefusesEveryOtherHost"},
			{"internal/managedtools", "TestDownloadsFollowOnlyRedirectsToTheReleaseHosts"},
			{"internal/cli", "TestAReleaseBuildHasNoFixtureReleaseSource"},
		},
	},
	{
		ID: "T06", Category: CatSupply,
		Title:      "The converter beside the Companion is not the one the release shipped",
		Asset:      "the converter, which reads every map a user converts",
		Vector:     "A file replaced after the release was unpacked, or a bundle assembled with the wrong platform's build; or a synced asset whose bytes changed in transit.",
		Mitigation: "When the release's bundle manifest lists the converter, its SHA-256 must match before it is run; a mismatch is a refusal, not a warning. Synced assets are verified before they are published anywhere.",
		Evidence: []Evidence{
			{"internal/converter", "TestABundledConverterWhoseDigestDisagreesIsRefused"},
			{"internal/converter", "TestABundledConverterListedInTheManifestIsVerified"},
			{"internal/assetsync", "TestTamperedBytesArePublishedNowhere"},
		},
	},
	{
		ID: "T07", Category: CatSupply,
		Title:      "A server sends more than it promised, or a map download is cut off half-written",
		Asset:      "the machine's disk, and the integrity of the asset cache",
		Vector:     "A response longer than the declared size, or a connection dropped mid-write leaving a partial file that a later run treats as complete.",
		Mitigation: "Asset sync reads against the declared size and publishes nothing until it has verified, so an interrupted sync leaves nothing half-done and is cheap to finish.",
		Evidence: []Evidence{
			{"internal/assetsync", "TestATruncatedTransferIsRefused"},
			{"internal/assetsync", "TestAnInterruptedSyncIsCheapToFinishAndReadsNothingHalfDone"},
		},
	},
	{
		ID: "T08", Category: CatSupply,
		Title:      "A check on the converter that could not run is treated as one that passed",
		Asset:      "the decision to run the converter at all",
		Vector:     "No converter beside the Companion, an unreadable bundle manifest, a `protocol` answer that is not one document or names a contract this build cannot drive. Each is a moment where a program that wants to be helpful runs something anyway.",
		Mitigation: "Every one of them is a refusal. No converter is an error naming the file and the override, never a fall-back to one; an unreadable manifest vouches for nothing; a malformed or incompatible protocol answer stops the run before the converter is used.",
		Evidence: []Evidence{
			{"internal/converter", "TestNoBundledConverterIsASentenceNamingTheOverride"},
			{"internal/converter", "TestAnUnreadableBundleManifestIsARefusal"},
			{"internal/converter", "TestMalformedProtocolOutputIsRefused"},
			{"internal/converter", "TestAnIncompatibleProtocolIsRefusedBeforeTheBuildIsUsed"},
		},
	},
	{
		ID: "T09", Category: CatSupply,
		Title:      "A developer's own converter is mistaken for the one the release shipped",
		Asset:      "the meaning of \"verified\" wherever a converter is shown",
		Vector:     "AUCOM_MAPIO_BINARY names a local build. If it were reported like the bundled copy, results produced with an unreviewed program would look like results the release produced.",
		Mitigation: "The override is its own constructor and its own mode. It is labelled UNVERIFIED on every surface that shows a converter, and nothing arrives at it by falling through a bundled resolution that failed.",
		Evidence: []Evidence{
			{"internal/converter", "TestTheDeveloperOverrideIsUnverifiedAndSaysSo"},
			{"internal/cli", "TestConverterStatusReportsAnOverrideAsUnverified"},
		},
	},
	{
		ID: "T10", Category: CatSupply,
		Title:      "A profile points at a file outside the directory it named, or at one that is not a program",
		Asset:      "the executable that actually runs",
		Vector:     "A user-path route whose relative path climbs out of the directory the user chose; a PATH route that looks up a name the profile never declared; a data file presented as a program.",
		Mitigation: "A user path is resolved against the chosen directory and refused if it leaves it. A PATH lookup finds only the commands the route names. A file that is not executable is refused by name.",
		Evidence: []Evidence{
			{"internal/acquire", "TestAUserPathCannotReachOutsideTheDirectoryItNames"},
			{"internal/acquire", "TestANonExecutableFileIsRefused"},
			{"internal/acquire", "TestASystemPathResolutionLooksUpOnlyTheCommandsTheOptionNames"},
		},
	},

	// --- an archive is unpacked --------------------------------------------
	{
		ID: "T11", Category: CatArchive,
		Title:      "An archive writes outside the directory it was extracted into",
		Asset:      "every file the user can write",
		Vector:     "A member named `../../.ssh/authorized_keys` or `/etc/passwd`; a directory on the way to a member that is already a symbolic link; a destination name that is already a hard link to something else.",
		Mitigation: "Names are checked before anything is written, the resolved parent is checked against the root again after creation, a first write is O_EXCL, and a REPLACING write renames into place rather than opening the destination — which is the only thing that cannot write through a hard link.",
		Evidence: []Evidence{
			{"internal/pack", "TestExtractRefusesAnArchiveWithATraversalName"},
			{"internal/pack", "TestExtractRefusesToEscapeThroughAPreexistingSymlink"},
			{"internal/pack", "TestReplacingAnExtractedFileDoesNotWriteThroughAHardLink"},
			{"internal/pack", "TestReadPK3RefusesUnsafeNames"},
			{"internal/pack", "TestReadPK3RefusesADirectoryMemberThatEscapes"},
			{"internal/assetsync", "TestMaterializeKeepsNestedPathsAndRefusesEscapingOnes"},
		},
	},
	{
		ID: "T12", Category: CatArchive,
		Title:      "An archive expands to more than the machine has",
		Asset:      "the machine's disk and memory",
		Vector:     "A compression bomb, a member count bomb, or a PAK directory whose offsets point far past the end of the file.",
		Mitigation: "A budget on member count, on each member and on the total, applied to what the archive DECLARES before anything is read, and again to what is actually produced.",
		Evidence: []Evidence{
			{"internal/pack", "TestReadPK3RefusesACompressionBomb"},
			{"internal/pack", "TestReadPAKRefusesAnOffsetBomb"},
			{"internal/pack", "TestExtractStopsAtTheBudget"},
			{"internal/pack", "TestReadPK3RefusesTooManyMembersForTheBudget"},
		},
	},
	{
		ID: "T13", Category: CatArchive,
		Title:      "A member lies about itself, or the archive is truncated",
		Asset:      "the correctness of everything downstream of an extraction",
		Vector:     "A declared size that does not match the bytes; a name with no terminator; a file cut short.",
		Mitigation: "Every member is read against its declaration and the mismatch is the error, rather than whatever the next reader made of the wrong bytes.",
		Evidence: []Evidence{
			{"internal/pack", "TestReadPK3RefusesAMemberThatLiesAboutItsSize"},
			{"internal/pack", "TestReadPK3RefusesATruncatedArchive"},
			{"internal/pack", "TestVerifyPAKReportsTruncation"},
			{"internal/pack", "TestExtractRefusesAMemberThatDoesNotMatchItsDeclaration"},
			{"internal/pack", "TestReadPAKRefusesAnUnterminatedName"},
		},
	},
	{
		ID: "T14", Category: CatArchive,
		Title:      "Two members that are one file on the user's filesystem",
		Asset:      "which of two files the user ends up with",
		Vector:     "`maps/E1M1.bsp` and `maps/e1m1.bsp` in one archive, on macOS or Windows, where the second silently replaces the first.",
		Mitigation: "Case collisions are detected in the archive and refused, with a case key that does not depend on the machine's locale.",
		Evidence: []Evidence{
			{"internal/pack", "TestExtractRefusesACaseCollision"},
			{"internal/pack", "TestPAKRefusesDuplicateAndCaseCollidingMembers"},
			{"internal/pack", "TestCaseKeyHasNoLocaleInIt"},
		},
	},
	{
		ID: "T15", Category: CatArchive,
		Title:      "An archive delivers something that is not a file, or a file that runs",
		Asset:      "the user's machine",
		Vector:     "A symbolic-link member, a device node, or a member whose stored mode makes it executable.",
		Mitigation: "Only regular files are packed or extracted. Extracted files are 0644 — never the archive's idea of a mode, which for PAK does not exist and for PK3 is the packer's umask.",
		Evidence: []Evidence{
			{"internal/pack", "TestExtractedFilesAreNotExecutable"},
			{"internal/pack", "TestReadPK3RefusesASymlinkMember"},
			{"internal/pack", "TestCollectRefusesSymlinksAndDevices"},
		},
	},

	// --- a process runs ----------------------------------------------------
	{
		ID: "T16", Category: CatExecution,
		Title:      "An option value or a path becomes a second command",
		Asset:      "the user's machine",
		Vector:     "A map filename containing `; rm -rf ~`, an option value with backticks, a path with spaces and metacharacters.",
		Mitigation: "os/exec with an argv, never a command line and never a shell. Every value is one element, and the preview a user approves is built from the same resolution the run uses.",
		Evidence: []Evidence{
			{"internal/job", "TestAnInjectionPayloadIsOneLiteralArgvElementAndNeverRuns"},
			{"internal/profile", "TestOptionValuesReachArgvAsSingleLiteralElements"},
			{"internal/profile", "TestPathsWithSpacesAndMetacharactersArePassedLiterally"},
			{"internal/job", "TestAnOptionValueThatIsNotItsTypeIsRefusedBeforeAnythingRuns"},
			{"internal/engine", "TestAwkwardPathsAndValuesArriveLiterally"},
		},
	},
	{
		ID: "T17", Category: CatExecution,
		Title:      "A tool inherits the user's environment, and with it their credentials",
		Asset:      "every secret in the user's environment: tokens, proxy credentials, LD_PRELOAD",
		Vector:     "os/exec with no Env inherits the parent's. None of that is in the document the user approved: \"run qbsp on my map\" would also mean \"and give it my AWS credentials\".",
		Mitigation: "The environment is constructed from three narrowing sources, none of which is the parent's whole environment. PATH is absent from all three and the validator refuses a document that asks for it.",
		Evidence: []Evidence{
			{"internal/job", "TestTheProcessInheritsNothingItWasNotGiven"},
			{"internal/engine", "TestTheEngineDoesNotInheritTheCompanionsEnvironment"},
			{"internal/profile", "TestAnActionInheritsNothingUnlessItSaysSo"},
		},
	},
	{
		ID: "T18", Category: CatExecution,
		Title:      "A job reads or writes outside the roots it was given",
		Asset:      "the user's files, and the game installation",
		Vector:     "An input path outside the declared roots; an output that is a symbolic link to somewhere else; a request that tries to name its own workspace; staging content into the game's own directories.",
		Mitigation: "Roots are declared and checked, a symlinked output is not published, the workspace path comes from the executor and not from the request, and staging refuses the game's own directories and any name that is a path.",
		Evidence: []Evidence{
			{"internal/job", "TestAnInputOutsideTheDeclaredRootsIsRefused"},
			{"internal/job", "TestASymlinkedOutputIsNotPublished"},
			{"internal/job", "TestTheWorkspacePathCannotBeOverriddenByARequest"},
			{"internal/engine", "TestStageRefusesTheGamesOwnDirectories"},
			{"internal/engine", "TestStageRefusesANameThatIsAPath"},
			{"internal/engine", "TestStageRefusesASymbolicLinkInTheSource"},
		},
	},
	{
		ID: "T19", Category: CatExecution,
		Title:      "A tool never ends, floods, or outlives the program supervising it",
		Asset:      "the machine's disk and memory, and the user's ability to stop things",
		Vector:     "A compiler in an infinite loop; one printing gigabytes; one that forks a child which keeps the pipe open after the parent exits.",
		Mitigation: "A timeout on the WHOLE run rather than per read, a bounded log in memory and on disk, SIGTERM before anything harsher, and a job that does not hang on a grandchild holding the pipe.",
		Evidence: []Evidence{
			{"internal/job", "TestATimeoutStopsTheProgramAndSaysSo"},
			{"internal/job", "TestAnOutputFloodIsBoundedInMemoryAndOnDisk"},
			{"internal/job", "TestAChildThatOutlivesItsParentDoesNotHangTheJob"},
			// AUCOM/AUT 229. The row said "bounded in memory and on disk" and
			// had one flood on one stream to show for it. These are the shapes
			// that flood differently: both streams at once, no newline at all,
			// bursts with the reader idle in between, two noisy jobs sharing a
			// supervisor, and a tree that declines to stop politely.
			{"internal/job", "TestBothStreamsFloodWithoutMixing"},
			{"internal/job", "TestAStreamWithNoNewlinesIsCountedAndStillBounded"},
			{"internal/job", "TestASlowFloodCrossesTheRetentionBoundariesAndStaysTrue"},
			{"internal/job", "TestTwoNoisyJobsKeepSeparateRecordsAndLogs"},
			{"internal/job", "TestAProcessTreeThatIgnoresSIGTERMIsStillStopped"},
			// The bound a measurement is held to has to come from the product.
			{"internal/job", "TestTheLimitsPublishWhatTheCaptureActuallyDoes"},
			{"internal/job", "TestALineCountIsKeptWhenNoRuleAsksForOne"},
			{"internal/converter", "TestAnInvocationThatHangsIsStoppedAndSaysSo"},
			{"internal/converter", "TestOutputPastTheCapIsRefusedRatherThanBuffered"},
			{"internal/converter", "TestCancellationSendsSIGTERMBeforeAnythingHarsher"},
		},
	},
	{
		ID: "T20", Category: CatExecution,
		Title:      "A tool's output steers the reader's terminal",
		Asset:      "the user's ability to believe what they are shown",
		Vector:     "ANSI escapes in a compiler's output: move the cursor, repaint what is above, make a failed build look like one that passed.",
		Mitigation: "The raw log keeps the exact bytes as evidence. The user view is derived from it: valid UTF-8, no control characters but tab, then redaction — in that order, so nothing hides inside an escape sequence.",
		Evidence: []Evidence{
			{"internal/job", "TestTheUserViewRemovesWhatWouldSteerATerminal"},
			{"internal/job", "TestInvalidUTF8SurvivesRawAndIsRepairedForTheReader"},
		},
	},
	{
		ID: "T21", Category: CatExecution,
		Title:      "A subprocess prints half a document and a caller acts on it",
		Asset:      "every decision made from a subprocess's structured output",
		Vector:     "A program exits 0 having printed a warning before its JSON, or half a document, or a document with something appended. Each decodes into a partially filled struct.",
		Mitigation: "The JSON reader refuses an empty body and trailing content, and a run's exit status and stderr are kept rather than replaced by whatever the decode made of it.",
		Evidence: []Evidence{
			{"internal/converter", "TestRunJSONRefusesAnythingThatIsNotOneDocument"},
			{"internal/converter", "TestMalformedProtocolOutputIsRefused"},
			{"internal/converter", "TestACrashKeepsItsExitCodeAndItsStderr"},
		},
	},

	// --- the local API -----------------------------------------------------
	{
		ID: "T59", Category: CatExecution,
		Title:      "A map from Auto-Pigeon makes the user's compiler read a file, or set its own options",
		Asset:      "the files on the machine that compiles a map somebody else may save, and the BSP a hosted game then serves to other readers",
		Vector:     "A co-editor saves a revision whose text names files the compiler opens: worldspawn `wad` entries that are absolute or climb with `..`, an `_external_map`, a Quake III `model`/`_remap`/`_celshader`/`_indexmap` value with `../`, a face texture written as a Windows path (`C:\\…`, `..\\…`), or a worldspawn key ericw light applies as its own setting (`_radlights`, `_logfile`, `_gamedir`). Or the text is shaped so a guard and the compiler read it differently: a fence texture `{fence` that moves a brace counter, a `;` comment one tokenizer has and the other has not, a backslash before a closing quote.",
		Mitigation: "internal/build/mapconfine.go and cmd/mapio/canonical.go (NEW_434): an input with a SourceRef that is map text is never copied; the bundled converter's `canonical-map` (protocol 1.1, required in the handshake; no converter means the map is refused) parses it with go/mapio/quake3map (Q3Map2's tokenizer), every token is held to a rule ericw's and Q3Map2's tokenizers read alike, lengths and counts are bounded, the key policy refuses `_external_map`, worldspawn's file-valued light settings and qbsp's file settings (`wadpath`, `xwadpath`, `aliasdef`, `texturedefs`, `add`; NEW_440) and file/shader keys that are absolute or climb, writes every WAD entry as one plain `.wad` file name (what follows the last `/`, `\\` or `:`, so a drive-relative `C:name.wad` loses its drive; a folder-only entry is dropped; a Windows device name, another extension or a character Windows cannot hold refuses the map; NEW_440) and keeps every other key, and the map is serialized (mapfile.Write's layout, mapfile.FormatNumber's spelling, the sign of a zero kept) into a new file created exclusively in the build's own input folder, then parsed again and compared; the Companion checks the folder, the name and what was written. Any fault refuses the whole map. Arguments come from the profile as an argv (T16), never from the map.",
		Evidence: []Evidence{
			{"cmd/mapio", "TestFenceTexturesCannotHideAnExternalMap"},
			{"cmd/mapio", "TestAnEscapedQuoteCannotOpenAStringOnlyTheCompilerSees"},
			{"cmd/mapio", "TestNoQuoteIsLeftOpenAndNoTextLiesBeyondTheEnd"},
			{"cmd/mapio", "TestEntityLineInjectionIsReadAsAnEntity"},
			{"cmd/mapio", "TestATextureTokenIsAPlainNameInsideTheGame"},
			{"cmd/mapio", "TestWorldspawnCannotSetTheCompilersFiles"},
			{"cmd/mapio", "TestAnExternalMapReferenceIsRefused"},
			{"cmd/mapio", "TestQuake3KeysNameFilesInsideTheGame"},
			{"cmd/mapio", "TestValidMapsOfEveryGameKeepTheirMeaning"},
			{"cmd/mapio", "TestTheCanonicalMapCommandWritesANewFileOrRefuses"},
			{"cmd/mapio", "TestAWADEntryIsOnePlainFileNameOnEveryPlatform"},
			{"cmd/mapio", "TestTheDriveRelativeWADEntryDoesNotSurviveTheCopy"},
			{"cmd/mapio", "TestAnEscapedQuoteCannotCarryAPathIntoTheWADList"},
			{"cmd/mapio", "TestWorldspawnCannotNameTheCompilersWADFoldersOrDefinitionFiles"},
			{"internal/build", "TestAnAutoPigeonInputIsCanonicalAndALocalOneIsNot"},
			{"internal/build", "TestWithNoConverterAMapFromAutoPigeonIsRefused"},
			{"internal/build", "TestMapKeysNeverBecomeCompilerArguments"},
			{"internal/build", "TestTheCanonicalCopyCannotBeRedirected"},
		},
		Residual: &Residual{
			What: "ericw qbsp itself was not run on a Windows host: the boundary refuses `\\` and `:` in a texture token and writes " +
				"WAD entries as plain names whose Windows resolution is checked natively by cmd/mapio " +
				"TestWindowsOpensTheCopysWADNamesInsideTheFolder (build workflow, windows-latest) against GetFullPathName, not " +
				"through qbsp (NEW_440); a Windows device name is still accepted as a texture token; the compilers' own memory safety on bytes the rule admits is not certified; the rest of " +
				"ericw light's lighting vocabulary stays settable from worldspawn; and a WAD or texture file from Auto-Pigeon is " +
				"binary content this boundary does not read.",
			Why: "The boundary is enforced in the Companion before any compiler starts, and is what NEW_434 and NEW_440 own; a " +
				"qbsp run on a Windows host, the compiler audit and the release verdict belong to the independent NEW_445 check " +
				"and to HITL.",
			Owner:  "NEW_434 and NEW_440 implementation, pending NEW_445 independent check and HITL acceptance",
			Review: "2027-01-08",
		},
	},
	{
		ID: "T22", Category: CatLocalAPI,
		Title:      "A name that resolves to 127.0.0.1 makes a hostile page same-origin",
		Asset:      "the local API, which can start processes",
		Vector:     "`http://rebound.example/` with a DNS record pointing at loopback. The browser treats it as that origin's own server.",
		Mitigation: "The Host header must name a loopback address or `localhost`. A rebound request arrives with `Host: rebound.example` and is refused before anything reads it. The listener binds loopback only.",
		Evidence: []Evidence{
			{"internal/web", "TestAForgedHostIsRefused"},
			{"internal/web", "TestListenBindsLoopbackOnly"},
		},
	},
	{
		ID: "T23", Category: CatLocalAPI,
		Title:      "A page on another origin drives the executor",
		Asset:      "the local API",
		Vector:     "Any page the user has open scripts requests at a guessable local port.",
		Mitigation: "The credential is a header, never a cookie, so there is no ambient credential and no CSRF surface. A cross-origin page cannot set a custom header without a preflight and this server answers none. Origin and Sec-Fetch-Site are checked as well.",
		Evidence: []Evidence{
			{"internal/web", "TestCrossOriginAPIRequestsAreRejected"},
			{"internal/web", "TestAPageOnAnotherSiteIsRefusedEvenWithAToken"},
			{"internal/web", "TestSameOriginAndOriginlessRequestsAreAllowed"},
			{"internal/web", "TestMutatingRoutesRejectGET"},
		},
	},
	{
		ID: "T24", Category: CatLocalAPI,
		Title:      "A route that forgot to be authenticated",
		Asset:      "the local API",
		Vector:     "One handler added without the guard. The failure is invisible until somebody finds it.",
		Mitigation: "The guard is asserted over the route table rather than per handler, so a new route with no guard fails a test. Responses are uncacheable, and there is no filesystem-browsing route at all.",
		Evidence: []Evidence{
			{"internal/web", "TestTheAPINeedsItsToken"},
			{"internal/web", "TestEveryAPIRouteIsGuarded"},
			{"internal/web", "TestAPIResponsesAreNotCached"},
			{"internal/web", "TestThereIsNoFilesystemBrowsingRoute"},
		},
	},
	{
		ID: "T25", Category: CatLocalAPI,
		Title:      "A path segment from a URL is joined onto a filesystem path",
		Asset:      "every file the user can read",
		Vector:     "`GET /api/jobs/..%2f..%2f..%2fetc%2fpasswd/logs`.",
		Mitigation: "A job id is checked against the shape this program mints before it is joined onto anything, in the store rather than at each call site.",
		Evidence: []Evidence{
			{"internal/web", "TestAJobIdFromAURLCannotReachOutsideTheStore"},
			{"internal/job", "TestAJobIdIsRefusedWhenItIsNotOneThisPackageMinted"},
		},
	},
	{
		ID: "T26", Category: CatLocalAPI,
		Title:      "A request or a document carries a member the reader silently ignores",
		Asset:      "the correspondence between what was reviewed and what happens",
		Vector:     "A field added by an attacker, or by a newer publisher, that this build does not know about and therefore does not show to the user — while some other component does act on it.",
		Mitigation: "Strict decoding everywhere a document or a request is read: an unknown member is an error naming its path, not a member dropped.",
		Evidence: []Evidence{
			{"internal/web", "TestUnknownFieldsAreRejected"},
			{"internal/profile", "TestUnknownMemberIsReportedWithItsPath"},
			{"internal/aub", "TestAnUnknownSchemaVersionIsRefused"},
		},
	},

	// --- credentials -------------------------------------------------------
	{
		ID: "T54", Category: CatLocalAPI,
		Title:      "Another account on the same computer reads the API token from the local page",
		Asset:      "the local API, which can start processes, and the AUB session it acts with",
		Vector:     "`GET /` carries this run's token and loopback TCP is reachable by every OS account, so a second account on a shared machine fetches the page and scrapes the token (`NEW_342` lead, reproduced cross-uid in `NEW_348`).",
		Mitigation: "Each connection's owner is asked of the operating system once, when it is accepted (Linux: /proc/net/tcp and /proc/net/tcp6, the peer socket's uid, an IPv4-mapped dual-stack client included; Windows: the IPv4 and IPv6 TCP owner tables, the owner PID and its token SID; macOS since NEW_353A: the kernel's socket list, sysctl net.inet.tcp.pcblist_n, each socket's so_uid, read without cgo). A connection a different account opened, one whose owner the platform did not name, and every connection on a platform that cannot ask at all (no released one) is refused on every route, the page included, before anything is served (NEW_349: an AF_INET6 client to ::ffff:127.0.0.1 was listed only in tcp6 and was served).",
		Evidence: []Evidence{
			{"internal/web", "TestAnotherAccountsConnectionIsRefusedEverywhere"},
			{"internal/web", "TestThisAccountsOwnConnectionGetsThePage"},
			{"internal/web", "TestSocketOwnerReadsThePeersRowNotOurs"},
			{"internal/web", "TestOwnerPIDFromTableReadsTheWindowsLayout"},
			{"internal/web", "TestAnUnidentifiedPeerIsRefusedEverywhere"},
			{"internal/web", "TestAMappedIPv6PeerIsIdentified"},
			{"internal/web", "TestSocketOwnerReadsAMappedPeersRowInTCP6"},
			{"internal/web", "TestOwnerPIDFromTable6ReadsAMappedPeer"},
			{"internal/web", "TestUIDFromPCBListReadsTheMacLayout"},
			{"internal/web", "TestAMacPeerIsIdentifiedByItsSocketOwner"},
			{"internal/web", "TestAPlatformThatCannotAskIsRefusedEverywhere"},
			{"internal/web", "TestASecondAccountsRealConnectionIsAnotherAccount"},
		},
		Residual: &Residual{
			What: "The macOS and Windows lookups are proved natively for this account's own connections (the CI test jobs on " +
				"macos-latest and windows-latest), and a real second account's connection (nobody, through sudo) is judged another " +
				"account's on Linux and macOS where a non-interactive sudo exists; on Windows no second account has connected. " +
				"On every platform a lookup that fails refuses the connection, so a kernel that changed the macOS list layout " +
				"refuses this account too until the reader is updated.",
			Why: "The peer chooses its own socket, so on a platform that can answer, \"no answer\" is something another account can " +
				"ask for (NEW_349); on Linux a live loopback peer in this network namespace is always in /proc/net/tcp or tcp6. " +
				"The Linux path is measured with a real second uid (NEW_348 n2-cross-uid.txt) and a real dual-stack client (NEW_349).",
			Owner:  "andrea-dintino (maintainer)",
			Review: "2027-03-31",
		},
	},
	{
		ID: "T27", Category: CatCredential,
		Title:      "The AUB session token reaches a place a tool or a stranger can read it",
		Asset:      "the user's Auto-Pigeon account",
		Vector:     "A token in an argv, in a child's environment, in a profile document, or in the asset cache beside the files it fetched.",
		Mitigation: "The executor is never given a credential. No token reaches a profile, a request, an argument array or an environment, and nothing in the asset cache carries one. config.json is 0600 and its directory 0700.",
		Evidence: []Evidence{
			{"internal/cli", "TestNothingInTheAssetCacheCarriesTheCredential"},
			{"internal/cli", "TestTheConfigFileHoldingTheTokenIsNotReadableByOthers"},
			{"internal/binding", "TestATokenCannotEnterAPortableProfile"},
			{"internal/job", "TestTheProcessInheritsNothingItWasNotGiven"},
		},
		Residual: &Residual{
			What: "The AUB session token is stored in config.json at 0600, not in the operating system's keychain. " +
				"Any process running as the same user can read it.",
			Why: "Keychain, DPAPI and Secret Service all need cgo or a third-party dependency, and this program has neither — " +
				"which is also what makes its supply chain checkable at all (see T45). The boundary this does not cross was " +
				"already there: a process running as the user can read config.json whatever is in it.",
			Owner:  "andrea-dintino (maintainer)",
			Review: "2027-03-31",
		},
	},
	{
		ID: "T28", Category: CatCredential,
		Title:      "A credential a tool printed ends up in a log attached to a bug report",
		Asset:      "any credential the Companion never held and cannot know about",
		Vector:     "A compiler that echoes its environment, a downloader printing an Authorization header, a URL with userinfo.",
		Mitigation: "Redaction is a safety net over the user view, not the boundary. Literals the program holds are matched exactly; patterns catch what a tool printed that this program never saw. Very short values are not treated as secrets, because redacting them would destroy the log and protect nothing.",
		Evidence: []Evidence{
			{"internal/job", "TestACredentialDoesNotSurviveIntoWhatAUserReads"},
			{"internal/job", "TestAShortValueIsNotTreatedAsASecret"},
		},
	},
	{
		ID: "T30", Category: CatCredential,
		Title:      "A compatibility report sends more than the person chose to send",
		Asset:      "the user's own maps, logs and paths",
		Vector:     "A \"help us fix this\" form that quietly attaches the build log, which contains the path to their home directory and whatever the tool printed.",
		Mitigation: "Consent is four booleans defaulting to none, and the report records what was chosen so \"did not share\" and \"shared, and there was none\" stay distinguishable. There is no member that can hold a map, a log or a path. A credential or a path is REFUSED and named, not quietly redacted — a user must not be handed a document they believe they wrote.",
		Evidence: []Evidence{
			{"internal/feedback", "TestNothingIsAttachedWithoutConsent"},
			{"internal/feedback", "TestAReportCarryingASecretAPathOrAnAddressIsRefused"},
			{"internal/feedback", "TestADiagnosticCannotCarryTheToolsOutput"},
			{"internal/feedback", "TestTheReportHasNowhereToPutAFile"},
			{"internal/web", "TestTheReportRouteRefusesAPathInsteadOfScrubbingIt"},
		},
	},

	// --- deep links --------------------------------------------------------
	{
		ID: "T31", Category: CatDeepLink,
		Title:      "A link that is not a join link is followed anyway",
		Asset:      "which server this machine is told to contact",
		Vector:     "`https://evil.invalid/join/x`, which looks similar enough that a lenient parser follows it — and its host is somebody else's choice.",
		Mitigation: "One parser, accepting this scheme and the bare opaque id and nothing else. A query string, a fragment or another scheme is refused with a message showing what a link looks like.",
		Evidence: []Evidence{
			{"internal/hostgame", "TestOnlyTheSchemeAUBPublishedIsFollowed"},
			{"internal/urischeme", "TestTheSchemeIsTheOneTheParserAccepts"},
		},
	},
	{
		ID: "T32", Category: CatDeepLink,
		Title:      "A registered handler launches something the moment a link is clicked",
		Asset:      "the user's machine, from any web page that can emit a link",
		Vector:     "A scheme handler registered as `companion game join %u --approve`, or one that goes through a shell, or one where the URL can become two arguments.",
		Mitigation: "The registered command is `game open` (244F), which has no approval flag: it checks the link's shape before anything else, records it for the Companion's page and raises that page, and starts nothing; the page redeems the link once and a join still takes a fresh review and an approval. The URL is one argv element through a field code, quoted on Windows, with no shell on any platform.",
		Evidence: []Evidence{
			{"internal/urischeme", "TestTheRegisteredCommandOnlyEverShowsAPlan"},
			{"internal/urischeme", "TestTheURLArrivesAsOneArgumentOnEveryPlatform"},
			{"internal/urischeme", "TestWindowsRegistrationIsPerUserAndQuotesBothTheBinaryAndTheURL"},
			{"internal/hostgame", "TestNothingLaunchesWithoutApproval"},
			{"cmd/companion", "TestEveryPackageRegistersTheHandlerTheSameWay"},
			{"internal/joinintent", "TestALinkIsRecordedNotRedeemedAndRedeemedOnlyOnce"},
			{"internal/joinintent", "TestATicketNeverOutlivesItsLifetime"},
			{"internal/web", "TestAPendingLinkIsRedeemedOnceAndStartsNothing"},
		},
	},
	{
		ID: "T33", Category: CatDeepLink,
		Title:      "A handler survives the program it points at, or cannot be removed",
		Asset:      "the user's desktop configuration",
		Vector:     "An uninstall that leaves `autopigeon://` pointing at a deleted binary; or a registration that rewrote somebody's mimeapps.list and cannot put it back.",
		Mitigation: "The executable is resolved and checked before anything is written. Unregistering removes exactly what registering wrote and leaves every other association and section alone. The Windows installer's key carries uninsdeletekey, so an uninstall takes the handler with it.",
		Evidence: []Evidence{
			{"internal/urischeme", "TestAHandlerIsNeverPointedAtAnExecutableThatIsNotThere"},
			{"internal/urischeme", "TestUnregisteringLeavesEverySomebodyElsesAssociationAlone"},
			{"internal/urischeme", "TestWindowsUnregisteringDeletesOnlyThisSchemesKey"},
			{"cmd/companion", "TestUninstallingRemovesTheHandlerOnEveryPackagedPlatform"},
		},
	},
	{
		ID: "T34", Category: CatDeepLink,
		Title:      "A forged hosted game sends a player somewhere, or hands them a different map",
		Asset:      "what the player connects to and what they run",
		Vector:     "A resolution naming files this account may not download, join-content files that are not the package the game names, a manifest that stages outside the game directory, a game that changed between setup and launch, or an engine the machine does not have.",
		Mitigation: "One readiness model (internal/joinready) decides, in order: the game is live and joinable, there is an engine for its runtime (the host's runtime never picks an executable), the owned program and game folder are bound, and the join content is readable, re-checked against AUB's manifest rules on this machine, verified file by file through assetsync against the package digest the lease names, and staged atomically into a managed base directory that only links the owned game. Ready is reported only after the job service previewed the command. A fresh ticket is spent only immediately before the launch, and the revision, package and endpoint are revalidated against the setup; the person's one Join press is the approval (operator, 2026-09-23: joining is atomic), the program started is the owned one the setup bound, and the exact command stays shown after the start and in Jobs.",
		Evidence: []Evidence{
			{"internal/hostgame", "TestABytesMismatchIsRefused"},
			{"internal/hostgame", "TestAJoinIsRefusedBeforeADownloadWhenTheContentIsNotThisAccountsToHave"},
			{"internal/hostgame", "TestAMissingEngineIsRefusedByNameAndBeforeTheDownload"},
			{"internal/hostgame", "TestAPortIsNeverInvented"},
			{"internal/hostgame", "TestAUBsWarningsReachThePerson"},
			{"internal/hostgame", "TestAGameThatChangedDuringSetupIsRefusedAfterTheFreshTicket"},
			{"internal/hostgame", "TestSetupNeverSpendsATicket"},
			{"internal/hostgame", "TestTwoTabsApprovingAtOnceStartOneGame"},
			{"internal/joincontent", "TestThisMachineRefusesWhatAUBRefusesEvenIfAUBServedIt"},
			{"internal/joincontent", "TestATamperedServedFileNeverReachesTheStage"},
			{"internal/joincontent", "TestTheOverlayLinksTheOwnedGameAndWritesNothingIntoIt"},
			{"internal/joinready", "TestReadyIsOnlyReportedAfterTheServicePreviewedTheCommand"},
		},
		Residual: &Residual{
			What: "The server host and port a join connects to come from AUB's resolution and are not independently verified. " +
				"A compromised deployment can point a player's engine at any address.",
			Why: "There is nothing for this machine to check them against: the endpoint is the deployment's own runtime fact, " +
				"and AUB is the authority for it. What IS checked is everything that decides what RUNS — the map bytes against " +
				"two independent digests, the engine profile against its grant, and the whole command against the person's approval. " +
				"An endpoint is where a game connects, not what it executes.",
			Owner:  "andrea-dintino (maintainer)",
			Review: "2027-03-31",
		},
	},

	// --- two instances -----------------------------------------------------
	{
		ID: "T35", Category: CatRace,
		Title:      "Two instances write the same local state and one change disappears",
		Asset:      "the binding store, which is where approvals live, and config.json",
		Vector:     "The GUI server and a `companion` invocation in a terminal both read bindings.json, each changes a different binding, both write. Atomic writes make both succeed and one change is gone, with no error anywhere — an approval lost, or one somebody withdrew resurrected.",
		Mitigation: "A cross-process lock, and every write reads inside it: every write to the binding store goes through binding.Update, and config.json through config.Update.",
		Evidence: []Evidence{
			{"internal/lockfile", "TestOnlyOneWriterIsEverInsideTheCriticalSection"},
			{"internal/approval", "TestConcurrentGrantsAndWithdrawalsLoseNoUnrelatedBinding"},
			{"internal/config", "TestAChangeByAnotherInstanceIsNotUndoneByThisOne"},
			{"internal/config", "TestConcurrentUpdatesAllLand"},
		},
	},
	{
		ID: "T36", Category: CatRace,
		Title:      "A lock left behind by a killed process makes the program unusable, or is broken too eagerly",
		Asset:      "the ability to write local state at all",
		Vector:     "An O_EXCL lock record is not released by the kernel when its holder dies. Break it too eagerly — or break whatever is at its path after judging what WAS there — and two writers proceed; never break it and one kill -9 wedges the program.",
		Mitigation: "The holder refreshes the lock's modification time; a lock nobody has refreshed for a minute (or whose holder's process is gone, where that is asked for) is broken. Every change of the lock — create, judge-and-break, refresh, release — is made holding the operating system's lock on a never-removed guard file, which the kernel releases when its holder dies: of two processes that both judged a lock abandoned, the second finds the first's live lock and waits, and no old holder releases or refreshes its replacement. A rename before the removal (the earlier mitigation) did not close that window (NEW_368). A holder whose lock was broken says so and deletes nothing; With reports work whose lock was lost. Companions from before the guard (v1.332 and earlier) are not excluded by it.",
		Evidence: []Evidence{
			{"internal/lockfile", "TestAnAbandonedLockIsBrokenAndTheTakeoverIsReported"},
			{"internal/lockfile", "TestALiveLockIsRefreshedAndNeverJudgedAbandoned"},
			{"internal/lockfile", "TestAHolderWhoseLockWasBrokenSaysSoAndDeletesNothing"},
			{"internal/lockfile", "TestWithReleasesTheLockWhenTheBodyFails"},
			{"internal/lockfile", "TestAStaleBreakerNeverRemovesTheLockThatReplacedIt"},
			{"internal/lockfile", "TestAnOldHoldersReleaseNeverRemovesTheLockThatReplacedIt"},
			{"internal/lockfile", "TestAnOldHeartbeatNeverRefreshesTheLockThatReplacedIt"},
			{"internal/lockfile", "TestAnotherProcessesStaleBreakNeverRemovesThisProcessesLock"},
			{"internal/lockfile", "TestAProcessKilledHoldingTheGuardDoesNotKeepIt"},
			{"internal/lockfile", "TestWithReportsAProtectionLostDuringTheWork"},
			{"internal/selfupdate", "TestTwoUpdatesThatFindADeadHoldersLockNeverBothActivate"},
		},
	},
	{
		ID: "T37", Category: CatRace,
		Title:      "Concurrent jobs share a workspace, collide over artifacts, or leak processes",
		Asset:      "the correctness of every build running at once",
		Vector:     "Two builds of the same map writing into one directory; two jobs publishing an artifact of the same name; a soak that leaves goroutines or processes behind.",
		Mitigation: "One directory per job, artifacts namespaced by job, concurrency bounded, and one native file chooser at a time.",
		Evidence: []Evidence{
			{"internal/job", "TestConcurrentJobsAreBoundedAndDoNotShareAWorkspace"},
			{"internal/job", "TestArtifactsOfDifferentJobsDoNotCollide"},
			{"internal/job", "TestNoGoroutinesOrProcessesSurviveASoak"},
			{"internal/pathpick", "TestSecondDialogIsRefusedWhileOneIsOpen"},
		},
	},

	// --- the machine misbehaves --------------------------------------------
	{
		ID: "T38", Category: CatRecovery,
		Title:      "A crash leaves a job saying `running` with nothing running",
		Asset:      "the user's trust in what the program says, and their unfinished work",
		Vector:     "A laptop lid, a power cut, a kill -9 during a build. The record says running; nothing is. The WRONG repair is re-running whatever was unfinished, which is how one interrupted publish becomes two.",
		Mitigation: "Recovery changes the record to say the true thing — interrupted, meaning nobody knows how this ended — and never re-runs it. Running it again is a new job the user asks for. A heartbeat, not a pid, distinguishes a crashed job from one another process is supervising right now.",
		Evidence: []Evidence{
			{"internal/job", "TestARestartMarksAnAbandonedJobInterruptedAndNeverRerunsIt"},
			{"internal/job", "TestRecoveryLeavesAJobAnotherProcessIsStillSupervising"},
			{"internal/job", "TestTheHeartbeatFollowsThisProcessesOwnJobsOnly"},
			{"internal/web", "TestRestartPreservesStateAndRunsNothingTwice"},
			{"internal/job", "TestAQueuedJobIsNotStartedByAShutdown"},
		},
	},
	{
		ID: "T39", Category: CatRecovery,
		Title:      "A state file is corrupt, and reading it as empty resets a security decision",
		Asset:      "the configuration and the verified asset cache",
		Vector:     "A file truncated by a crash or a full disk. A program that treats an unreadable file as an absent one resets whatever it recorded.",
		Mitigation: "A missing file is empty state and no error; a file that exists and cannot be read is an error, and an asset cache that lost or changed bytes is caught on verify.",
		Evidence: []Evidence{
			{"internal/config", "TestLoadFromMalformedFileIsAnError"},
			{"internal/config", "TestMigrateRefusesAMalformedFile"},
			{"internal/assetsync", "TestVerifyCatchesACacheThatLostOrChangedBytes"},
		},
	},
	{
		ID: "T40", Category: CatRecovery,
		Title:      "A full disk or a read-only directory leaves half of something behind",
		Asset:      "every file this program writes",
		Vector:     "A write that fails partway. A config file truncated to nothing takes the stored session with it; an archive half-written looks like a package.",
		Mitigation: "Every mutable file is written through a temporary file and a rename, so a failed write leaves the previous content. An unwritable directory is reported by name BEFORE anything is read into memory and half-changed.",
		Evidence: []Evidence{
			{"internal/config", "TestAnUnwritableConfigDirectoryIsReportedAndChangesNothing"},
			{"internal/lockfile", "TestAnUnwritableDirectoryIsRefusedBeforeAnythingIsRead"},
			{"internal/pack", "TestCreateLeavesNothingBehindWhenItFails"},
			{"internal/pack", "TestAFailedReplacementLeavesTheOriginalFileIntact"},
			{"internal/engine", "TestAFailedStagingLeavesNothingBehind"},
			{"internal/config", "TestAMutationThatFailsWritesNothing"},
		},
	},
	{
		ID: "T41", Category: CatRecovery,
		Title:      "A path with non-ASCII characters, or one longer than the platform allows",
		Asset:      "whether the program works at all for people whose names are not ASCII",
		Vector:     "A home directory called `C:\\Users\\Zoë`; a map under a deeply nested project; an archive member whose name is longer than the format's field, or one carrying a NUL that ends it early for an engine reading a C string.",
		Mitigation: "Two answers for two different places, and the difference is deliberate. A FILESYSTEM path is somebody's home directory and must work: non-ASCII round-trips through the config file and reaches argv literally. An ARCHIVE member path becomes a path on a stranger's machine and is printable ASCII only — a PAK name field declares no encoding, ZIP has two and a flag that is often wrong, and case-collision detection is exactly correct on ASCII and merely plausible on Unicode. Anything else is REFUSED, naming the byte and its offset, never transliterated into a name the author did not choose.",
		Evidence: []Evidence{
			{"internal/pack", "TestCheckEntryPathLength"},
			{"internal/pack", "TestCaseKeyHasNoLocaleInIt"},
			{"internal/pack", "TestTheCaseKeyCannotBeReachedByALocaleDependentCharacter"},
			{"internal/pack", "TestAnOverlongUnicodeNameIsRefusedRatherThanTruncated"},
			{"internal/pack", "TestANonASCIIMemberNameIsRefusedByNameAndNotTranslated"},
			{"internal/pack", "TestANULInAMemberNameIsCalledOutSeparately"},
			{"internal/config", "TestANonASCIIPathRoundTripsThroughTheConfigFile"},
			{"internal/config", "TestADeeplyNestedConfigPathEitherWorksOrSaysWhy"},
			{"internal/engine", "TestAwkwardPathsAndValuesArriveLiterally"},
		},
	},
	{
		ID: "T42", Category: CatRecovery,
		Title:      "There is no native file dialog on this machine",
		Asset:      "whether the GUI is usable on a headless or minimal desktop",
		Vector:     "A CI runner, a minimal window manager, a machine with no zenity and no kdialog. A program that assumed one shows a blank page.",
		Mitigation: "The absence is its own error value, and the page falls back to its text fields. A helper that fails, or returns something that is not a directory, is refused rather than used.",
		Evidence: []Evidence{
			{"internal/pathpick", "TestPickWithoutAHelperReportsErrNoHelper"},
			{"internal/pathpick", "TestPickRefusesWhatAHelperReturns"},
			{"internal/pathpick", "TestPickReportsAHelperThatFailed"},
			{"internal/pathpick", "TestCancellation"},
		},
	},
	{
		ID: "T43", Category: CatRecovery,
		Title:      "The network goes away mid-operation, or the machine sleeps and wakes elsewhere",
		Asset:      "the ability to keep working, and the integrity of what was half-done",
		Vector:     "A laptop suspended during a sync; a VPN that changes which hosts resolve; an offline machine asked to build.",
		Mitigation: "An interrupted sync is cheap to finish and reads nothing half-done. Offline, the Companion says what it cannot resolve rather than doing less of it; nothing it runs needs the network, because nothing it runs is downloaded.",
		Evidence: []Evidence{
			{"internal/assetsync", "TestResolvingCurrentOfflineSaysWhatIsMissing"},
			{"internal/assetsync", "TestAnInterruptedSyncIsCheapToFinishAndReadsNothingHalfDone"},
		},
	},
	{
		ID: "T44", Category: CatRecovery,
		Title:      "Antivirus holds or quarantines the converter shipped beside the Companion",
		Asset:      "the first run on a Windows machine",
		Vector:     "Defender or a third-party scanner opens the freshly unpacked auto-pigeon-mapio.exe, and the exec fails with a sharing violation for a second or two — or the file is quarantined and never appears.",
		Mitigation: "A missing converter or program is reported by name with what to do about it, rather than as a generic exec failure, and resolution is retried on the next start.",
		Evidence: []Evidence{
			{"internal/converter", "TestNoBundledConverterIsASentenceNamingTheOverride"},
			{"internal/job", "TestAMissingExecutableSaysWhatToDoAboutIt"},
		},
		Manual: "On a Windows machine with Defender real-time protection ON: unpack a release bundle, then immediately run " +
			"`companion converter version`. " +
			"Expected: either it prints the converter's version, or it fails naming auto-pigeon-mapio.exe and a second run succeeds. " +
			"Not expected: an error that does not name a file.",
		Residual: &Residual{
			What: "No automated test exercises a real antivirus scanner holding a file open. The evidence above is the " +
				"structural property — a missing file is named — not an observation of Defender.",
			Why: "A scanner cannot be driven from CI, and a fake one that returns a sharing violation would be testing the " +
				"fake. The manual procedure above is the observation, run before a Windows release.",
			Owner:  "andrea-dintino (maintainer)",
			Review: "2027-03-31",
		},
	},

	{
		ID: "T53", Category: CatRecovery,
		Title:      "A copied, moved or restored job store stops another Companion's running build",
		Asset:      "a build somebody else is running — a 60-minute LIGHT — and the user's trust that copying state is harmless",
		Vector:     "Somebody copies a Companion's state (a backup, a preview sandbox, a second instance) while a job runs, and starts a Companion on the copy. Its recovery reads the copied record, finds the kernel still has that pid with that start time, and SIGKILLs the ORIGINAL compiler's group (Q3_017E: q3map2 -light, 44 minutes in).",
		Mitigation: "Identity and ownership are checked separately, immediately before any signal: a recorded process is stopped only when this store launched it — the same canonical store path, the same store and job-directory inodes, the same boot id and pid namespace, the program still in this store's own workspace — and the supervisor that launched it is verifiably gone. A copy, a move or a restore can carry the record and never makes those true; such a record is marked interrupted in the copy, says nothing was stopped, and nothing is signalled. A live supervisor keeps its job whatever its heartbeat says. Outside Linux nothing is ever signalled.",
		Evidence: []Evidence{
			{"internal/job", "TestR02RecoveringACopiedStoreLeavesTheOriginalBuildRunning"},
			{"internal/job", "TestR03StartingAServiceOnACopiedStoreLeavesTheOriginalBuildRunning"},
			{"internal/job", "TestR04PeriodicRecoveryOfACopyNeverSignalsTheOriginal"},
			{"internal/job", "TestR01RestartingTheGenuineStoreStopsItsOwnAbandonedBuild"},
			{"internal/job", "TestR06ALiveSupervisorKeepsItsBuildWhateverItsHeartbeatSays"},
			{"internal/job", "TestR16ARelocatedOrRestoredStoreIsNotPermission"},
		},
		Residual: &Residual{
			What: "Linux only, by design: Windows and macOS read no process identity, so an abandoned tree a crashed Companion left there " +
				"is reported (interrupted, nothing stopped) and not cleaned up. An engine run from its game folder carries no " +
				"working-directory proof, so for it a store restored to its own path whose filesystem reused BOTH inode numbers " +
				"would still read as the original. A pid can in principle be reused in the microseconds between the check and the kill.",
			Why: "A taskkill by pid alone is the guess this row exists to forbid, and the dependency-free platform identities do " +
				"not exist; the restore race needs a deleted store, a dead supervisor and two reused inodes at once; pidfd " +
				"cannot signal a whole group.",
			Owner:  "andrea-dintino (maintainer)",
			Review: "2027-04-30",
		},
	},

	// --- the release -------------------------------------------------------
	{
		ID: "T45", Category: CatRelease,
		Title:      "The artifact contains something it says it does not",
		Asset:      "the licence of everything shipped, and the user's ability to know what they are running",
		Vector:     "A converter staged back into the binary with go:embed; a Go dependency added without anybody deciding; a game asset packaged into somebody's PK3.",
		Mitigation: "The module graph is read out of the BINARY, not out of go.mod, and it is empty. CI fails on a staged converter, on a go:embed directive in that package, and on any committed executable anywhere in the tree. The packaging policy holds unknown content for review rather than including it.",
		Evidence: []Evidence{
			{"internal/release", "TestThisProgramLinksNoExternalModule"},
			{"internal/release", "TestTheArtifactHoldsOnlyTheCompanionAndItsAULIBSContracts"},
			{"cmd/companion", "TestNoticesCoverEveryRedistributedComponent"},
			{"internal/pack", "TestPolicyRefusesAKnownAssetByContent"},
			{"internal/pack", "TestPolicyHoldsWhatItKnowsNothingAbout"},
		},
	},
	{
		ID: "T46", Category: CatRelease,
		Title:      "A shipped binary is handed out under the wrong licence, or a copyleft one with no offer of its source",
		Asset:      "compliance with the licences of the programs this project distributes",
		Vector:     "A copyleft program shipped beside the Companion without a corresponding-source offer, or a component list or notices file that quietly omits or mislabels what is shipped beside it — the converter listed as MIT alone, which would describe the whole archive as MIT, or an archive without the Apache-2.0 text and NOTICE its library requires.",
		Mitigation: "Any component shipped beside the Companion under a copyleft licence must carry a corresponding-source URL. The one component this project distributes besides itself today — the converter — is Apache-2.0 AND MIT and must be listed as both, with both texts and the library's NOTICE in a notices file beside it in the bundle; THIRD_PARTY_NOTICES.md must name it and its licences. The rest of the component list is derived from the built-in profiles, so a toolchain added without a licence cannot become invisible.",
		Evidence: []Evidence{
			{"internal/release", "TestEveryShippedCopyleftComponentOffersItsSource"},
			{"internal/release", "TestTheConverterIsListedUnderBothOfItsLicences"},
			{"cmd/companion", "TestNoticesCoverEveryRedistributedComponent"},
		},
	},
	{
		ID: "T47", Category: CatRelease,
		Title:      "A release nobody can check the bytes of",
		Asset:      "a downloader's ability to tell the published artifact from a substituted one",
		Vector:     "No checksums, or checksums generated separately from the artifacts and out of step with them.",
		Mitigation: "Checksums and the SBOM are generated FROM the built directory and the built binary. The SBOM is byte-identical between two runs of one build, so it can be published beside a digest of itself.",
		Evidence: []Evidence{
			{"internal/release", "TestChecksumsDigestEveryReleasedFileAndNotItself"},
			{"internal/release", "TestTheSBOMIsValidJSONAndNamesEveryExternalProgram"},
			{"internal/release", "TestTheSBOMIsByteIdenticalWithoutATimestamp"},
			{"cmd/companion", "TestTheReleaseScriptProducesChecksumsAndAnSBOM"},
		},
	},
	{
		ID: "T48", Category: CatRelease,
		Title:      "An unsigned artifact, or a CI job that could sign one from a pull request",
		Asset:      "everybody who installs this program",
		Vector:     "No code signing certificate exists, so Gatekeeper and SmartScreen warn. The dangerous repair is a signing key in the workflow that every pull request runs.",
		Mitigation: "The verification workflow reads no secret, and a job of its own fails the moment one is added. The packaging says plainly that it is unsigned rather than implying otherwise, and the signing steps are written down as the procedure they will be.",
		Evidence: []Evidence{
			{"cmd/companion", "TestCIBuildsEverySupportedTarget"},
			{"cmd/companion", "TestThePackagingIsTruthfulAboutNotBeingSigned"},
		},
		Residual: &Residual{
			What: "Released artifacts are unsigned and un-notarized. macOS shows a Gatekeeper warning and Windows shows " +
				"SmartScreen on first run, and a user has no cryptographic way to tell a published build from a substituted one " +
				"beyond the published SHA256SUMS.",
			Why: "No Apple Developer ID and no Authenticode certificate exist for this project. Both cost money and identity " +
				"verification, and neither can be obtained by writing code. What exists instead is stated truthfully everywhere " +
				"it matters, and the procedures are written down so the day a certificate exists is a day of running them.",
			Owner:  "andrea-dintino (maintainer)",
			Review: "2027-03-31",
		},
	},
	{
		ID: "T49", Category: CatRelease,
		Title:      "An uninstall takes the user's work with it, or leaves the machine changed",
		Asset:      "build history, granted profiles and their bindings",
		Vector:     "A package script that deletes ~/.config and ~/.cache; or one that leaves an autopigeon:// handler pointing at a deleted binary.",
		Mitigation: "Package scripts touch nothing under any user's home: they run as root and cannot know whose files those are. Removing user data is a per-user command the person runs themselves, which says exactly what it will delete and requires confirmation. The Windows handler key carries uninsdeletekey and the Linux one is a file the package owns.",
		Evidence: []Evidence{
			{"cmd/companion", "TestNoPackageScriptTouchesUserData"},
			{"cmd/companion", "TestUninstallingRemovesTheHandlerOnEveryPackagedPlatform"},
			{"internal/cli", "TestUninstallShowsWhatItWouldDeleteAndDeletesNothingWithoutConfirmation"},
			{"internal/cli", "TestUninstallPurgeRemovesOnlyThisProgramsDirectories"},
		},
	},
	{
		ID: "T55", Category: CatSupply,
		Title:      "A managed toolchain release is not what its release says, unpacks outside its folder, or is changed once installed",
		Asset:      "the compiler every built-in build profile runs, and the rest of the user's disk",
		Vector:     "A release asset replaced after publication, a download cut short, a republished version with other bytes, an archive with a `../` or absolute name, a link, two names that are one file on Windows or macOS, a zip bomb, a library missing beside a program, or an x86 build on an ARM machine; or, after installation, a program or library in the managed folder replaced by one that prints the same version.",
		Mitigation: "internal/managedtools checks the release manifest's schema, tag, version, target, acceptance and SHA-256 against GitHub's listing and its own asset digest before downloading; hashes the archive against both before unpacking; unpacks into a staging folder under bounds on entries and bytes, refusing every escaping, absolute, linked, device-named or case-colliding entry; checks every file against the archive's own file list and each program's header against this processor; and makes the installation one rename. Nothing refused is run; the active installation is untouched; a version seen with other bytes is an integrity event and never installed. The installation records each file's SHA-256, and the executor starts nothing of one whose files no longer match or that has no record (VerifyProgram, AUCOM #58): it is installed again beside the old folder. That catches a changed or damaged file, not somebody who rewrites the record as well, who already runs code as this user.",
		Evidence: []Evidence{
			{"internal/managedtools", "TestEveryArchiveThatIsNotWhatItsReleaseSaysIsRefused"},
			{"internal/managedtools", "TestAnInstallationThatIsNotWhatItsArchiveListedIsNotReadyAndIsReplaced"},
			{"internal/managedtools", "TestAReplacementThatFailsKeepsTheOldFolderAndStillRefusesIt"},
			{"internal/job", "TestAProgramThatFailsVerificationIsNeverRun"},
			{"internal/managedtools", "TestIneligibleReleasesAreRefusedForTheirReasonAndAnOlderOneIsChosen"},
			{"internal/managedtools", "TestAVersionRepublishedWithOtherBytesIsAnIntegrityEventAndNeverInstalled"},
			{"internal/managedtools", "TestAFailedVersionCheckLeavesThePriorVersionActive"},
			{"internal/managedtools", "TestAnUnwritableToolsFolderFailsAndSaysWhere"},
			{"internal/web", "TestTheManagedEricWIsVerifiedAndBindsQuake1AndQuakeIIToOneInstallation"},
		},
		Residual: &Residual{
			What: "The digests a managed toolchain is checked against are published in the same GitHub release as the archive, " +
				"so they prove the download is the one the release describes, not who published it: an attacker who can " +
				"publish a release in auto-pigeon/ericw-tools or auto-pigeon/q3map2 can publish matching digests.",
			Why: "The releases are not signed and publish no attestation this build can verify; the trust root is the " +
				"allowlisted official repository and its own qualification records (operator, 2026-10-28). The page and the " +
				"install record say \"not signed\" rather than imply otherwise, and every update is offered, never applied unasked.",
			Owner:  "operator (HITL), NEW_367",
			Review: "2027-04-28",
		},
	},
	{
		ID: "T56", Category: CatRace,
		Title:      "A managed toolchain is switched under a build that is using it",
		Asset:      "the reproducibility of every build, and the build that is running",
		Vector:     "An update activates between two stages of a pipeline, so one map is compiled by two versions; or replaces a program file a running compile has open; or removes the version a queued job pinned; or two Companions install the same release at once and leave half an installation.",
		Mitigation: "Every version is its own folder and is never changed after its rename; a job pins absolute paths at admission. Activation happens only while no job uses the old folder and no pipeline holds the server's tool gate, which every build.Runner.Run holds for its whole length, and it rewrites every binding of the tool in one locked write. The previous version is kept; pruning skips anything in use. One install per tool across processes, by its lock file.",
		Evidence: []Evidence{
			{"internal/managedtools", "TestUpdateNowWaitsForWorkAndKeepsThePreviousInstallation"},
			{"internal/managedtools", "TestTwoCompanionsStartingTogetherDownloadEachArchiveOnce"},
			{"internal/managedtools", "TestOldInstallationsArePrunedButNeverTheActiveOrPrevious"},
			{"internal/web", "TestAnUpdateWaitsForARunningBuildAndTheNextBuildRecordsTheInstalledBytes"},
			{"internal/web", "TestAnActivationNeverLandsWhileAPipelineHoldsTheTools"},
		},
	},
	{
		ID: "T57", Category: CatSupply,
		Title:      "The Companion's own update puts a program in its folder that is not the release, or that cannot start",
		Asset:      "the program that runs every build and game, the converter beside it, and the folder the person keeps it in",
		Vector:     "A Companion bundle whose converter is not the one its release names, a missing or extra file, other bytes, a link or an escaping name in the archive; a staged copy changed after it was checked; a link or another user's file where a program should be; a mutable plan or journal used to make the updater write elsewhere or run something; a disk that fills mid-swap; a new version that never serves.",
		Mitigation: "internal/managedtools checks the Companion's release manifest (schema, tag, version, bundled_release verdict, converter version and protocol, SHA-256 and size against GitHub's listing and digest) and unpacks the archive against the bundle manifest inside it, which must pair this Companion with exactly that converter; a proving start of the staged program must pass. internal/selfupdate writes only the running bundle's own folder, resolved from the executable and never from a file, and only the files the old and new bundle manifests list, each re-hashed; it refuses links, folders, reparse points and other users' files there, checks free space, writes the journal — every owned path's old and new SHA-256 — before anything moves, reconciles forward and back by the bytes actually present (never by recorded progress, never moving a file that is neither bundle's), proves the result in place and rolls back on any failure, rolls back an interrupted swap at the next start and a version that starts three times without serving, records rolled_back only after reading every file back and otherwise recovery_needed — then no start serves the folder, no new update begins and nothing kept is removed until `selfupdate recover` (which also runs from the copy kept in previous/) finishes it. The journal is read only as this user's plain file, is validated (schema, member paths, duplicates, digests) before any write it directs, and names no command; what is started afterwards is the program it put in place with a fixed argument list. A folder it cannot write, and macOS, are never replaced: the update is downloaded and verified and a person puts it in place.",
		Evidence: []Evidence{
			{"internal/managedtools", "TestEveryCompanionBundleThatIsNotWhatItsReleaseSaysIsRefused"},
			{"internal/managedtools", "TestABundleThatFailsItsProvingStartIsNeverStaged"},
			{"internal/managedtools", "TestAProtectedInstallationIsDownloadedButNeverReplacedByTheCompanion"},
			{"internal/selfupdate", "TestEveryUnsafeReplacementIsRefusedBeforeAFileMoves"},
			{"internal/selfupdate", "TestAFailureAtAnyStepOfTheSwapLeavesTheOldBundle"},
			{"internal/selfupdate", "TestAnInterruptedSwapIsRolledBackAtTheNextStart"},
			{"internal/selfupdate", "TestACandidateThatNeverBecomesReadyIsRolledBackAfterThreeStarts"},
			{"internal/selfupdate", "TestAJournalThatIsALinkIsNotRead"},
			{"internal/selfupdate", "TestAKillAtAnyBoundaryOfTheSwapIsRecoveredByAFreshProcess"},
			{"internal/selfupdate", "TestAKillDuringRollbackIsFinishedByAFreshProcess"},
			{"internal/selfupdate", "TestABlockedRestoreIsRecoveryNeededAndBlocksTheNextUpdateUntilFinished"},
			{"internal/selfupdate", "TestAJournalThatCannotBeTrustedIsNeverActedOn"},
			{"internal/cli", "TestAStartAfterAnUnfinishedRollbackRefusesToServeUntilRecovered"},
		},
		Residual: &Residual{
			What: "As T55: the digests a Companion release is checked against are published in the same release, so an attacker " +
				"who can publish a release in auto-pigeon/auto-pigeon-companion can publish a matching bundle; and a person who can " +
				"write the Companion's own portable folder could already replace its program without any updater.",
			Why: "The releases are not signed (operator, 2026-10-28); every update is offered, never applied unasked, and the " +
				"page says \"not signed\". A portable folder's write permission is the person's own.",
			Owner:  "operator (HITL), NEW_368",
			Review: "2027-04-28",
		},
	},
	{
		ID: "T58", Category: CatRace,
		Title:      "The Companion replaces itself under work, or work starts while it does",
		Asset:      "a running build, conversion, download or game, and a request that arrives during the restart",
		Vector:     "\"Update now\" stops the Companion while a build or a toolchain install runs; a request admitted between the idle check and the stop starts a job the restart then loses; a second launch or a protocol link starts a Companion halfway through the swap.",
		Mitigation: "The restart waits while anything in ActiveWork runs, a pipeline holds the tool gate, or a toolchain is being installed or switched. At the boundary it closes an admission fence, waits for the requests already admitted, and looks again: a request that arrives then is answered 503 companion_updating, retryable, with nothing started; Auto-build passes the same fence. The swap holds the configuration's start lock, so a launch waits for the files to be in place. Another Companion process sharing the tools folder is waited for too: every pipeline holds a use lease there (internal/tooluse) and the replacement takes the bundle's switch gate first. A gate is published, reclaimed, refreshed and released only under the tools folder's OS-lock guard and by the identity it was published with, so a stale observer or an old holder never removes or keeps alive another holder's gate. Nothing running is killed for an update.",
		Evidence: []Evidence{
			{"internal/web", "TestTheUpdateFenceWaitsForAdmittedWorkAndRefusesNewWorkRetryably"},
			{"internal/web", "TestWhileTheCompanionStopsForAnUpdateWorkIsRefusedAndReadsAnswer"},
			{"internal/web", "TestRestartForUpdateStopsOnlyAnIdleServer"},
			{"internal/managedtools", "TestUpdateNowStagesAProvedBundleAndRestartsOnlyWhenIdle"},
			{"internal/managedtools", "TestTheCompanionRestartWaitsForAToolchainUpdateInProgress"},
			{"internal/tooluse", "TestAnotherProcessesLeaseHoldsASwitchAndTheSwitchHoldsNewLeasesOut"},
			{"internal/tooluse", "TestAdmissionAndSwitchNeverBothProceed"},
			{"internal/tooluse", "TestAStaleReclaimerNeverRemovesTheGateThatReplacedIt"},
			{"internal/tooluse", "TestAnOldHoldersReleaseAndHeartbeatNeverTouchTheReplacement"},
			{"internal/tooluse", "TestAnotherProcessesStaleReclamationNeverRemovesThisProcessesGate"},
			{"internal/managedtools", "TestAnUpdateWhoseGateWasReclaimedDoesNotActivateUnderAnotherSwitchersGate"},
			{"internal/web", "TestAnotherProcessesBuildHoldsTheCompilerUpdate"},
			{"internal/web", "TestAPipelineKeepsTheProgramsItStartedWith"},
		},
	},
	{
		ID: "T51", Category: CatArchive,
		Title:      "A map package republishes somebody else's content",
		Asset:      "other people's textures, models and sounds — and the base game — that a map was built against",
		Vector:     "A Quake III map compiles against a content folder, a bound package and the installed game. The obvious package is a zip of whatever the compiler read, which republishes a third-party texture pack, or `pak0.pk3`'s files, under the author's name; a grant given for one archive is silently applied to another of the same name.",
		Mitigation: "internal/q3pack packages a file from the user's content only under a grant given for the archive it came from BY DIGEST, for the loose files, or for that one path — own work, a NAMED licence, or an explicit no. Without one the file is third-party-unresolved and is not packaged; the base game's folder is never packaged; a file whose bytes are a known released asset needs a grant of its own; an archive that changed since the build read it is refused. A file an engine needs and the archive will not carry stops the package unless that is accepted in writing, and the acceptance is recorded in the package.",
		Evidence: []Evidence{
			{"internal/q3pack", "TestWithoutAGrantOnlyTheMapIsPackagedAndTheArchiveIsRefused"},
			{"internal/q3pack", "TestDeniedRightsAreBlockedAndAcceptedOnlyInWriting"},
			{"internal/q3pack", "TestALicensedGrantNamesItsLicence"},
			{"internal/q3pack", "TestAGrantThatNamesNothingIsRefused"},
			{"internal/q3pack", "TestTheBaseGamesFilesAreNeverPackaged"},
			{"internal/q3pack", "TestAKnownCommercialFileNeedsAGrantOfItsOwn"},
			{"internal/q3pack", "TestAnArchiveThatClimbsOutOfItselfIsNotRead"},
			{"internal/web", "TestTheQuake3PackageJourneyThroughThePagesRoutes"},
		},
	},
	{
		ID: "T52", Category: CatRecovery,
		Title:      "Installing a map overwrites, shadows or removes something in the user's game",
		Asset:      "the game the user bought, their configuration, and every other archive in their game folder",
		Vector:     "An install copies an archive into `baseq3` over a file of the same name; or installs one whose map another archive already supplies, so the engine loads a different map and says nothing; or an uninstall removes a file the user has since replaced; or a cancelled install leaves half an archive where an engine will read it.",
		Mitigation: "The default install writes nothing into the game folder: internal/q3install builds a directory of its own that links the user's game and holds the archive, and never copies game data. The explicit target writes ONE file, placed so that an existing file cannot be replaced, with a receipt; removal deletes it only while it is still the bytes that were written. Before either, every member is looked up in what the engine searches first (measured on ioquake3), and a map something else would supply is refused. A failed or cancelled install removes what it wrote.",
		Evidence: []Evidence{
			{"internal/q3install", "TestAManagedInstallNeverWritesIntoTheGameFolder"},
			{"internal/q3install", "TestAGameFolderInstallIsOneFileAndIsRemovedOnlyWhileItIsThatFile"},
			{"internal/q3install", "TestAnExistingArchiveOfThatNameIsNotWrittenOver"},
			{"internal/q3install", "TestAMapThatSomethingElseWouldSupplyIsNotInstalled"},
			{"internal/q3install", "TestACancelledInstallLeavesNothing"},
			{"internal/q3install", "TestAModDirectoryMadeByTheInstallGoesWithItOnlyWhenEmpty"},
		},
	},
}
