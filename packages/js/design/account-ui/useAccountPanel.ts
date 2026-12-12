import { ApiError } from "@fpl/http-errors";
import {
  type FormEvent,
  useCallback,
  useEffect,
  useRef,
  useState,
} from "react";
import type { AccountPanelProps, AccountSession, ApiKey, SecurityEvent } from "./contracts";

export function useAccountPanel({
  session, commands, canWrite, putAvatar, LoadingState, ResponsiveImage,
}: AccountPanelProps) {
  const {
    changePassword: changeAccountPassword,
    createApiKey,
    listAccountSessions,
    listApiKeys,
    listSecurityEvents,
    updateProfile,
  } = commands;
  const { me } = session;
  const requestEpoch = useRef(0);
  const secretEpoch = useRef(0);
  const [open, setOpen] = useState<"account" | null>(null);
  const openRef = useRef(open);
  openRef.current = open;
  // An outstanding write must not issue new reads from a disposed panel.
  const refresh = async () => {
    if (openRef.current) await session.refresh();
  };
  const [tab, setTab] = useState("profile");
  const requestScope = useRef("");
  requestScope.current = `${open}:${tab}`;
  const tabRef = useRef(tab);
  tabRef.current = tab;
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [sessions, setSessions] = useState<AccountSession[]>([]);
  const [keys, setKeys] = useState<ApiKey[]>([]);
  const [securityEvents, setSecurityEvents] = useState<SecurityEvent[]>([]);
  const [displayName, setDisplayName] = useState(me.user.display_name);
  const [email, setEmail] = useState(me.user.email || "");
  const [keyName, setKeyName] = useState("");
  const [keyWrite, setKeyWrite] = useState(false);
  const [keyDuration, setKeyDuration] = useState("90");
  const [revealedKey, setRevealedKey] = useState("");
  const [revealedKeyCopied, setRevealedKeyCopied] = useState(false);
  const [currentPassword, setCurrentPassword] = useState("");
  const [changedPassword, setChangedPassword] = useState("");
  const [changedPasswordAgain, setChangedPasswordAgain] = useState("");

  const clearSecret = useCallback(() => {
    secretEpoch.current += 1;
    setRevealedKey("");
    setRevealedKeyCopied(false);
  }, []);

  const report = async (work: () => Promise<void>, mutation = true) => {
    const scope = requestScope.current;
    let epoch = requestEpoch.current;
    setError("");
    setNotice("");
    if (mutation) setBusy(true);
    try {
      const result = work();
      epoch = requestEpoch.current;
      await result;
    } catch (reason) {
      if (
        scope !== requestScope.current ||
        !openRef.current ||
        (!mutation && epoch !== requestEpoch.current)
      )
        return;
      setError(reason instanceof Error ? reason.message : "操作失败");
      if (reason instanceof ApiError && reason.status === 409) {
        await refresh();
        try {
          if (openRef.current === "account") await loadSecurity();
        } catch {
          /* Keep the original conflict visible; never replay the write. */
        }
      }
    } finally {
      if (mutation) setBusy(false);
    }
  };

  const loadSecurity = async () => {
    if (!openRef.current) return;
    const epoch = ++requestEpoch.current;
    const [sessionResult, keyResult, eventResult] = await Promise.all([
      listAccountSessions(),
      listApiKeys(),
      listSecurityEvents(),
    ]);
    if (epoch !== requestEpoch.current) return;
    setSessions(sessionResult.items);
    setKeys(keyResult);
    setSecurityEvents(eventResult.items);
  };

  const reload = async () => {
    setLoading(true);
    await report(loadSecurity, false);
    setLoading(false);
  };
  useEffect(() => {
    if (!open || tab === "profile") return;
    let current = true;
    setLoading(true);
    void report(loadSecurity, false).finally(() => {
      if (current) setLoading(false);
    });
    return () => {
      current = false;
      requestEpoch.current += 1;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, tab]);

  const saveProfile = async (event: FormEvent) => {
    event.preventDefault();
    await report(async () => {
      await updateProfile(displayName, email || null, me.user.revision);
      await refresh();
      setNotice("个人资料已保存。");
    });
  };

  const uploadAvatar = async (file: File | undefined) => {
    if (!file) return;
    await report(async () => {
      await putAvatar(file, me.user.revision);
      await refresh();
      setNotice("头像已更新。");
    });
  };

  const changePassword = async (event: FormEvent) => {
    event.preventDefault();
    if (changedPassword !== changedPasswordAgain) {
      setError("两次输入的新密码不一致");
      return;
    }
    await report(async () => {
      await changeAccountPassword(currentPassword, changedPassword);
      setCurrentPassword("");
      setChangedPassword("");
      setChangedPasswordAgain("");
      await refresh();
      await loadSecurity();
      setNotice("密码已修改，其他设备已退出。");
    });
  };

  const createKey = async (event: FormEvent) => {
    event.preventDefault();
    const epoch = ++secretEpoch.current;
    await report(async () => {
      const result = await createApiKey(
        keyName,
        keyWrite && canWrite
          ? ["studio:read", "studio:write"]
          : ["studio:read"],
        Number(keyDuration),
      );
      setKeyName("");
      if (openRef.current !== "account" || tabRef.current !== "keys") return;
      if (epoch === secretEpoch.current) {
        setRevealedKey(result.secret);
        setRevealedKeyCopied(false);
      }
      await loadSecurity();
    });
  };

  const copyRevealedKey = async () => {
    if (!revealedKey) return;
    const epoch = secretEpoch.current;
    await report(async () => {
      await navigator.clipboard.writeText(revealedKey);
      if (epoch !== secretEpoch.current) return;
      setRevealedKeyCopied(true);
      setNotice("Management API Key 已复制。");
    });
  };

  const close = () => {
    openRef.current = null;
    setOpen(null);
    requestEpoch.current += 1;
    setError("");
    setNotice("");
    clearSecret();
    setCurrentPassword("");
    setChangedPassword("");
    setChangedPasswordAgain("");
    setDisplayName(me.user.display_name);
    setEmail(me.user.email || "");
  };

  useEffect(() => {
    const showAccount = () => {
      clearSecret();
      setTab("profile");
      setOpen("account");
    };
    window.addEventListener("future-props:open-account", showAccount);
    return () => {
      window.removeEventListener("future-props:open-account", showAccount);
      openRef.current = null;
      requestEpoch.current += 1;
      secretEpoch.current += 1;
    };
  }, [clearSecret]);
  return {
    commands,
    canWrite,
    ResponsiveImage,
    LoadingState,
    loading,
    reload,
    busy,
    me,
    refresh,
    open,
    tab,
    setTab,
    error,
    notice,
    sessions,
    keys,
    securityEvents,
    displayName,
    setDisplayName,
    email,
    setEmail,
    keyName,
    setKeyName,
    keyWrite,
    setKeyWrite,
    keyDuration,
    setKeyDuration,
    revealedKey,
    revealedKeyCopied,
    currentPassword,
    setCurrentPassword,
    changedPassword,
    setChangedPassword,
    changedPasswordAgain,
    setChangedPasswordAgain,
    report,
    loadSecurity,
    saveProfile,
    uploadAvatar,
    changePassword,
    createKey,
    copyRevealedKey,
    close,
    clearSecret,
  };
}
