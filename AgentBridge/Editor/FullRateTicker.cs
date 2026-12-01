using System;
using System.Reflection;
using UnityEditor;

namespace LLMDevTools
{
    /// <summary>
    /// Keeps the editor loop running at full rate while the editor window is unfocused, so agent commands and test runs do not stall.
    /// Uses Unity's internal EditorApplication.SignalTick, and does nothing on Unity versions that lack it.
    /// </summary>
    [InitializeOnLoad]
    internal static class FullRateTicker
    {
        static FullRateTicker()
        {
            if (AssetDatabase.IsAssetImportWorkerProcess()) return;

            var signalTick = (EditorApplication.CallbackFunction)typeof(EditorApplication)
                .GetMethod("SignalTick", BindingFlags.Static | BindingFlags.NonPublic, null, Type.EmptyTypes, null)
                ?.CreateDelegate(typeof(EditorApplication.CallbackFunction));

            if (signalTick != null) EditorApplication.update += signalTick;
        }
    }
}
