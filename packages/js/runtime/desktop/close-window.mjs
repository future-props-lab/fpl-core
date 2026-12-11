/** Complete one close attempt with at most one discard decision. */
export async function closeWindow({save, stop, resume, confirm, finish, discard}) {
  let saved = false;
  let recoveryAttempted = false;
  const restore = async () => {
    if (recoveryAttempted) return;
    recoveryAttempted = true;
    await resume();
  };
  try {
    let failure;
    try { await save(); saved = true; } catch (error) { failure = error; }
    if (!failure && stop) {
      try { await stop(false); } catch (error) { failure = error; }
    }
    if (failure) {
      if (!await confirm(failure, {stage:saved?'stop':'save'})) {
        await restore();
        return false;
      }
      // Retrying service shutdown after a successful save never authorizes
      // discarding another window's edits or bypassing a task barrier.
      if (!saved && discard) await discard();
      if (stop) await stop(!saved);
    }
    await finish();
    return true;
  } catch (error) {
    // A failed retry must restore the successful save participants as well.
    // Recovery failure cannot replace the original actionable error.
    try { await restore(); } catch {}
    throw error;
  }
}

/** The application CLI owns shutdown. Discard concerns editor saves only;
 * task barriers and unknown control results never authorize OS signals. */
export async function stopService(service, discard) {
  const status = await service('stop', ...(discard ? ['--discard'] : []));
  if (status?.running !== false) throw Error('服务停止结果未确认，请查询应用状态后重试。');
}
