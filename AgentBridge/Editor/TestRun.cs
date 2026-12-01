using System;
using System.Collections.Generic;
using System.Text.Json.Nodes;

namespace LLMDevTools
{
    /// <summary>Progress and result of one test run. Created when a run is requested and kept until the next run replaces it.</summary>
    internal sealed class TestRun
    {
        public const string Running     = "running";
        public const string Ok          = "ok";
        public const string Error       = "error";
        public const string Incomplete  = "incomplete";
        public const string Interrupted = "interrupted";

        private readonly List<(string name, string message)> _failures = new();
        private readonly DateTime _started = DateTime.UtcNow;

        public string RunId    { get; } = Guid.NewGuid().ToString("N")[..8];
        public int    Expected { get; set; }
        public int    Passed   { get; private set; }
        public int    Failed   { get; private set; }
        public int    Skipped  { get; private set; }
        public string Outcome  { get; private set; }
        public string Message  { get; private set; }

        public bool Done     => Outcome != null;
        public int  Finished => Passed + Failed + Skipped;

        public void OnTestFinished(string name, bool failed, bool skipped, string message)
        {
            if (Done) return;
            if (failed)       { Failed++; _failures.Add((name, message)); }
            else if (skipped) Skipped++;
            else              Passed++;
        }

        /// <summary>Ends the run. A run that finished a different number of tests than it announced is reported as incomplete.</summary>
        public void Complete()
        {
            if (Done) return;
            if (Failed > 0)
            {
                Outcome = Error;
            }
            else if (Expected > 0 && Finished != Expected)
            {
                Outcome = Incomplete;
                Message = $"Finished {Finished} of {Expected} expected tests, so this result is not trustworthy.";
            }
            else
            {
                Outcome = Ok;
            }
        }

        public void Interrupt(string message) => End(Interrupted, message);
        public void Fail(string message)      => End(Error, message);

        private void End(string outcome, string message)
        {
            if (Done) return;
            Outcome = outcome;
            Message = message;
        }

        public JsonObject ToJson(string uid, string cmd)
        {
            var failures = new JsonArray();
            foreach (var f in _failures)
                failures.Add(new JsonObject { ["name"] = f.name, ["message"] = f.message });

            var resp = AgentBridge.MakeResponse(uid, cmd, Outcome ?? Running);
            resp["run_id"]          = RunId;
            if (Expected > 0) resp["expected"] = Expected;
            resp["passed"]          = Passed;
            resp["failed"]          = Failed;
            resp["skipped"]         = Skipped;
            resp["total"]           = Finished;
            resp["failures"]        = failures;
            resp["elapsed_seconds"] = (int)(DateTime.UtcNow - _started).TotalSeconds;

            var message = Done ? Message : "The run is still going. Call test_status with this run_id to wait for the result. Do not start another run.";
            if (!string.IsNullOrEmpty(message)) resp["message"] = message;
            return resp;
        }
    }
}
