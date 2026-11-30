using NUnit.Framework;

namespace LLMDevTools.Tests
{
    [TestFixture]
    public class TestRunTests
    {
        [Test]
        public void NewRun_ReportsRunningWithProgress()
        {
            var run = new TestRun { Expected = 3 };
            run.OnTestFinished("A", failed: false, skipped: false, message: null);

            var json = run.ToJson("uid", "run_editor_tests");

            Assert.That(run.Done, Is.False);
            Assert.That(json["status"].GetValue<string>(), Is.EqualTo("running"));
            Assert.That(json["run_id"].GetValue<string>(), Is.EqualTo(run.RunId));
            Assert.That(json["expected"].GetValue<int>(), Is.EqualTo(3));
            Assert.That(json["total"].GetValue<int>(), Is.EqualTo(1));
            Assert.That(json["message"].GetValue<string>(), Does.Contain("test_status"));
        }

        [Test]
        public void Complete_WithAllExpectedTestsPassing_IsOk()
        {
            var run = new TestRun { Expected = 2 };
            run.OnTestFinished("A", false, false, null);
            run.OnTestFinished("B", false, false, null);
            run.Complete();

            Assert.That(run.Outcome, Is.EqualTo(TestRun.Ok));
            Assert.That(run.ToJson("uid", "cmd")["total"].GetValue<int>(), Is.EqualTo(2));
        }

        [Test]
        public void Complete_WithFailure_IsErrorAndListsTheFailure()
        {
            var run = new TestRun { Expected = 2 };
            run.OnTestFinished("A", false, false, null);
            run.OnTestFinished("B", failed: true, skipped: false, message: "boom");
            run.Complete();

            var json = run.ToJson("uid", "cmd");

            Assert.That(run.Outcome, Is.EqualTo(TestRun.Error));
            Assert.That(json["failed"].GetValue<int>(), Is.EqualTo(1));
            Assert.That(json["failures"].AsArray()[0]["name"].GetValue<string>(), Is.EqualTo("B"));
        }

        [TestCase(0, 3)]
        [TestCase(1, 3)]
        [TestCase(5, 3)]
        public void Complete_WithWrongNumberOfTests_IsIncomplete(int finished, int expected)
        {
            var run = new TestRun { Expected = expected };
            for (var i = 0; i < finished; i++) run.OnTestFinished("T" + i, false, false, null);
            run.Complete();

            var json = run.ToJson("uid", "cmd");

            Assert.That(run.Outcome, Is.EqualTo(TestRun.Incomplete));
            Assert.That(json["message"].GetValue<string>(), Does.Contain($"{finished} of {expected}"));
        }

        [Test]
        public void Complete_WithUnknownExpectedCount_IsOk()
        {
            var run = new TestRun();
            run.OnTestFinished("A", false, false, null);
            run.Complete();

            Assert.That(run.Outcome, Is.EqualTo(TestRun.Ok));
        }

        [Test]
        public void Interrupt_ThenComplete_KeepsInterrupted()
        {
            var run = new TestRun { Expected = 1 };
            run.Interrupt("reload");
            run.OnTestFinished("A", false, false, null);
            run.Complete();

            Assert.That(run.Outcome, Is.EqualTo(TestRun.Interrupted));
            Assert.That(run.Finished, Is.EqualTo(0));
            Assert.That(run.ToJson("uid", "cmd")["message"].GetValue<string>(), Is.EqualTo("reload"));
        }

        [Test]
        public void Skipped_IsCountedSeparately()
        {
            var run = new TestRun { Expected = 2 };
            run.OnTestFinished("A", false, skipped: true, message: null);
            run.OnTestFinished("B", false, false, null);
            run.Complete();

            var json = run.ToJson("uid", "cmd");

            Assert.That(run.Outcome, Is.EqualTo(TestRun.Ok));
            Assert.That(json["skipped"].GetValue<int>(), Is.EqualTo(1));
            Assert.That(json["passed"].GetValue<int>(), Is.EqualTo(1));
        }

        [Test]
        public void TestStatus_WithUnknownRunId_ReturnsError()
        {
            var resp = AgentBridge.TestInvoke("test_status", "{\"run_id\":\"nope\"}");

            Assert.That(resp["status"].GetValue<string>(), Is.EqualTo("error"));
            Assert.That(resp["message"].GetValue<string>(), Does.Contain("No test run"));
        }
    }
}
