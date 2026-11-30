using System;
using System.Text.Json.Nodes;
using UnityEditor;
using UnityEditor.SceneManagement;
using UnityEditor.TestTools.TestRunner.Api;
using UnityEngine;

namespace LLMDevTools
{
#if UNITY_7000_0_OR_NEWER
    [Unity.Scripting.LifecycleManagement.NoAutoStaticsCleanup]
#endif
    internal static class TestRunner
    {
        // Callers time out after 120s, so each wait ends well before that and reports progress instead.
        private const double WaitSeconds = 90;

        private const string WaitHint = "Call test_status with the run_id to wait for the result. Never start another run while one is going.";

        private const string RunDescription = "Waits up to 90s. If the run is still going the status is 'running' and a run_id is returned: " +
                                              "call test_status to keep waiting, never re-run. " +
                                              "A status of 'incomplete' means fewer tests finished than expected, so do not trust the counts.";

        // The latest run. Only one run is active at a time.
        private static TestRun _current;

        private sealed class RunEditorTestsCmd : IAgentCommand
        {
            public string    Cmd         => "run_editor_tests";
            public string    Description => "Run Unity edit-mode tests. " + RunDescription;
            public ArgSpec[] Args        => new[]
            {
                new ArgSpec("filter",   "string", "", "Exact full test name"),
                new ArgSpec("group",    "string", "", "Suite or namespace prefix"),
                new ArgSpec("assembly", "string", "", ""),
            };

            public JsonObject Execute(string uid, string requestJson) =>
                RunTests(uid, Cmd, TestMode.EditMode, requestJson);
        }

        private sealed class RunPlayModeTestsCmd : IAgentCommand
        {
            public string    Cmd         => "run_playmode_tests";
            public string    Description => "Run Unity play-mode tests. " + RunDescription;
            public ArgSpec[] Args        => new[]
            {
                new ArgSpec("filter",   "string", "", "Exact full test name"),
                new ArgSpec("group",    "string", "", "Suite or namespace prefix"),
                new ArgSpec("assembly", "string", "", ""),
            };

            public JsonObject Execute(string uid, string requestJson) =>
                RunTests(uid, Cmd, TestMode.PlayMode, requestJson);
        }

        private sealed class TestStatusCmd : IAgentCommand
        {
            public string    Cmd         => "test_status";
            public string    Description => "Wait up to 90s for the current test run to finish, then return its progress or result. " +
                                            "Use it after run_editor_tests or run_playmode_tests returns 'running'.";
            public ArgSpec[] Args        => new[]
            {
                new ArgSpec("run_id", "string", "", "The run_id of the run that is still going. Omit for the latest run."),
            };

            public JsonObject Execute(string uid, string requestJson)
            {
                var id  = JsonUtility.FromJson<StatusParams>(requestJson).run_id;
                var run = _current;

                if (run == null || (!string.IsNullOrEmpty(id) && run.RunId != id))
                {
                    var e = AgentBridge.MakeResponse(uid, Cmd, "error");
                    e["message"] = "No test run with that id. It may have been lost in a domain reload. Start a new run.";
                    return e;
                }

                if (run.Done) return run.ToJson(uid, Cmd);

                WaitForRun(uid, Cmd, run);
                return null;
            }
        }

        private static JsonObject RunTests(string uid, string cmd, TestMode mode, string requestJson)
        {
            if (_current is { Done: false })
            {
                var busy = _current.ToJson(uid, cmd);
                busy["status"]  = "busy";
                busy["message"] = "A test run is already in progress, so nothing was started. " + WaitHint;
                return busy;
            }

            var p   = JsonUtility.FromJson<Params>(requestJson);
            var run = new TestRun();
            _current = run;

            // Tests cannot start while the editor is playing.
            // An edit-mode run never begins, and a play-mode run collides with the test runner driving play mode itself.
            // Either way api.Execute returns without starting anything, so the run never finishes.
            if (EditorApplication.isPlaying || EditorApplication.isPlayingOrWillChangePlaymode)
            {
                LeavePlayModeThen(uid, cmd, run, () => StartRun(uid, cmd, mode, p, run));
                return null;
            }

            StartRun(uid, cmd, mode, p, run);
            return null;
        }

        /// <summary>
        /// Leaves play mode and runs the action once the editor is back in edit mode.
        ///
        /// Answers the caller itself if a domain reload interrupts the wait, because a command that never replies is the failure this
        /// whole path exists to avoid.
        /// </summary>
        private static void LeavePlayModeThen(string uid, string cmd, TestRun testRun, Action run)
        {
            EditorApplication.playModeStateChanged += OnStateChanged;
            AssemblyReloadEvents.beforeAssemblyReload += OnReload;

            EditorApplication.ExitPlaymode();

            void Detach()
            {
                EditorApplication.playModeStateChanged -= OnStateChanged;
                AssemblyReloadEvents.beforeAssemblyReload -= OnReload;
            }

            void OnStateChanged(PlayModeStateChange change)
            {
                if (change != PlayModeStateChange.EnteredEditMode) return;

                Detach();

                // One tick later, so the editor has finished tearing play mode down before the run starts.
                EditorApplication.delayCall += () => run();
            }

            void OnReload()
            {
                Detach();
                testRun.Interrupt("Domain reload interrupted leaving play mode, so the tests did not run. Try again.");
                AgentBridge.Respond(testRun.ToJson(uid, cmd));
            }
        }

        /// <summary>Saves dirty scenes and starts the run. Only ever called in edit mode, which is what makes saving the scenes safe.</summary>
        private static void StartRun(string uid, string cmd, TestMode mode, Params p, TestRun run)
        {
            for (int i = 0; i < EditorSceneManager.sceneCount; i++)
            {
                var s = EditorSceneManager.GetSceneAt(i);
                if (s.isDirty && !string.IsNullOrEmpty(s.path))
                    EditorSceneManager.SaveScene(s);
            }

            var api      = ScriptableObject.CreateInstance<TestRunnerApi>();
            var listener = new Listener(run, api);
            api.RegisterCallbacks(listener);

            var filter = new Filter { testMode = mode };
            if (!string.IsNullOrEmpty(p.filter))   filter.testNames     = new[] { p.filter };
            if (!string.IsNullOrEmpty(p.group))    filter.groupNames    = new[] { p.group };
            if (!string.IsNullOrEmpty(p.assembly)) filter.assemblyNames = new[] { p.assembly };

            try
            {
                api.Execute(new ExecutionSettings(filter));
            }
            catch (Exception ex)
            {
                listener.Dispose();
                run.Fail(ex.Message);
                AgentBridge.Respond(run.ToJson(uid, cmd));
                return;
            }

            WaitForRun(uid, cmd, run);
        }

        /// <summary>Replies when the run finishes, or after <see cref="WaitSeconds"/> with the progress so far. The run keeps going either way.</summary>
        private static void WaitForRun(string uid, string cmd, TestRun run)
        {
            var deadline = EditorApplication.timeSinceStartup + WaitSeconds;

            EditorApplication.update += Tick;
            AssemblyReloadEvents.beforeAssemblyReload += OnReload;

            void Detach()
            {
                EditorApplication.update -= Tick;
                AssemblyReloadEvents.beforeAssemblyReload -= OnReload;
            }

            void Tick()
            {
                if (!run.Done && EditorApplication.timeSinceStartup < deadline) return;

                Detach();
                AgentBridge.Respond(run.ToJson(uid, cmd));
            }

            void OnReload()
            {
                Detach();
                run.Interrupt("Domain reload interrupted test run.");
                AgentBridge.Respond(run.ToJson(uid, cmd));
            }
        }

        [Serializable]
        private class Params
        {
            public string filter   = "";
            public string group    = "";
            public string assembly = "";
        }

        [Serializable]
        private class StatusParams
        {
            public string run_id = "";
        }

        private sealed class Listener : ICallbacks, IDisposable
        {
            private readonly TestRun       _run;
            private readonly TestRunnerApi _api;

            public Listener(TestRun run, TestRunnerApi api)
            {
                _run = run;
                _api = api;
                AssemblyReloadEvents.beforeAssemblyReload += OnBeforeAssemblyReload;
            }

            public void Dispose()
            {
                AssemblyReloadEvents.beforeAssemblyReload -= OnBeforeAssemblyReload;
                _api.UnregisterCallbacks(this);
                ScriptableObject.DestroyImmediate(_api);
            }

            private void OnBeforeAssemblyReload()
            {
                _run.Interrupt("Domain reload interrupted test run.");
                Dispose();
            }

            public void RunStarted(ITestAdaptor tests) => _run.Expected = tests.TestCaseCount;
            public void TestStarted(ITestAdaptor test) { }

            public void TestFinished(ITestResultAdaptor result)
            {
                if (result.Test.IsSuite) return;

                _run.OnTestFinished(
                    result.Test.FullName,
                    failed:  result.FailCount > 0,
                    skipped: result.SkipCount > 0 || result.InconclusiveCount > 0,
                    message: result.Message);
            }

            public void RunFinished(ITestResultAdaptor _)
            {
                if (_run.Done) return;
                _run.Complete();
                Dispose();
            }
        }
    }
}
