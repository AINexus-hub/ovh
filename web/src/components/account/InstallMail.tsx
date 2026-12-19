import { useEffect, useReducer, useRef, useState } from "react";
import { isAxiosError } from "axios";
import { Copy, Eye, EyeOff, KeyRound, Server } from "lucide-react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Chip } from "@/components/common/Chip";
import { Button } from "@/components/ui/button";
import type { InstallInfo } from "@/hooks/use-account";
import { fmtDateTime, fmtPattern } from "@/i18n/format";
import { api } from "@/lib/api";

const CACHE_TTL_MS = 12 * 60 * 60 * 1000;

export function installCacheUntil(now: number, expires: number) {
  return Math.min(expires, now + CACHE_TTL_MS);
}

type Password = { secret: string; expiration: string };
type Entry =
  | { status: "loading"; controller: AbortController }
  | { status: "ready"; password: Password; until: number; timer: number }
  | { status: "expired" }
  | { status: "failed"; message: "account.mailFailed" | "account.mailReadFailed" | "account.mailSecretFailed" };

// Owned by the account-keyed EmailsTab, not the global query/mutation cache.
export function useInstallPasswords(accountId: string) {
  const cache = useRef(new Map<number, Entry>()).current;
  const [, refresh] = useReducer((n: number) => n + 1, 0);
  useEffect(() => {
    function clear() {
      for (const entry of cache.values()) {
        if (entry.status === "loading") entry.controller.abort();
        if (entry.status === "ready") window.clearTimeout(entry.timer);
      }
      cache.clear();
    }
    function pageHide() { clear(); refresh(); }
    window.addEventListener("pagehide", pageHide);
    return () => { window.removeEventListener("pagehide", pageHide); clear(); };
  }, [cache, accountId]);

  async function retrieve(id: number) {
    const previous = cache.get(id);
    if (!accountId || (previous && previous.status !== "failed")) return;
    const controller = new AbortController();
    cache.set(id, { status: "loading", controller });
    refresh();
    try {
      const { data } = await api.post<Password>(`/ovh/account/email-history/${id}/retrieve-secret`, null, {
        params: { account: accountId }, signal: controller.signal,
      });
      if (controller.signal.aborted) return;
      const now = Date.now();
      const expires = Date.parse(data.expiration);
      if (!data.secret || !Number.isFinite(expires)) throw new Error("Invalid response");
      const until = installCacheUntil(now, expires);
      if (until <= now) {
        cache.set(id, { status: "expired" });
      } else {
        const timer = window.setTimeout(() => {
          cache.delete(id);
          if (expires <= Date.now()) cache.set(id, { status: "expired" });
          refresh();
        }, until - now);
        cache.set(id, { status: "ready", password: data, until, timer });
      }
    } catch (error) {
      if (controller.signal.aborted) return;
      const response = isAxiosError(error) ? error.response : undefined;
      if (response?.status === 410) {
        cache.set(id, { status: "expired" });
      } else {
        const code = response?.data?.code;
        const message = code === "INSTALL_EMAIL_UNAVAILABLE" ? "account.mailReadFailed"
          : code === "INSTALL_SECRET_UNAVAILABLE" ? "account.mailSecretFailed" : "account.mailFailed";
        cache.set(id, { status: "failed", message });
      }
    }
    refresh();
  }
  return { cache, retrieve };
}

function CopyValue({ label, value, until }: { label: string; value: string | (() => string); until?: number }) {
  const { t } = useTranslation();
  async function copy() {
    if (until && Date.now() >= until) {
      toast.error(t("account.mailCacheExpired"));
      return;
    }
    try {
      await navigator.clipboard.writeText(typeof value === "string" ? value : value());
      toast.success(t("common.copied"));
    } catch { toast.error(t("account.mailCopyFailed")); }
  }
  if (typeof value === "function") {
    return <Button variant="outline" size="sm" className="ml-auto" onClick={copy}><Copy />{label}</Button>;
  }
  return <Button variant="ghost" size="icon" className="h-8 w-8 shrink-0" aria-label={`${t("common.copy")} ${label}`} onClick={copy}><Copy /></Button>;
}

export function InstallMail({ info, entry, retrieve }: { info: InstallInfo; entry?: Entry; retrieve: () => void }) {
  const { t } = useTranslation();
  const [revealedUntil, setRevealedUntil] = useState<number>();
  const user = info.user;
  const host = info.ipv4 || info.host || info.ipv6;
  // Older mail responses only include OS and username, not the RDP hint.
  const rdp = info.rdp || info.rdpPort != null || /windows/i.test(info.os ?? "") ||
    (!info.os && !info.sshPort && /^(administrator|windows user)$/i.test(user ?? ""));
  const mailPort = rdp ? info.rdpPort : info.sshPort;
  const port = mailPort ?? (rdp ? 3389 : 22);
  const address = host && /^[a-z0-9:.][a-z0-9.:-]*$/i.test(host) ? host : undefined;
  const rdpAddress = address && `${address.includes(":") ? `[${address}]` : address}:${port}`;
  const ssh = !rdp && user && address && /^[a-z_][a-z0-9_-]*$/i.test(user)
    ? `ssh -p ${port} ${user}@${address}` : undefined;
  const fields = [
    [t("account.mailHost"), info.host], ["IPv4", info.ipv4], ["IPv6", info.ipv6],
    [t("account.mailOS"), info.os], [t("account.mailUser"), user],
    [t(rdp ? "account.mailRDPPort" : "account.mailSSHPort"), String(port), mailPort == null ? t("account.mailDefaultPort") : undefined],
    [rdp ? t("account.mailRDPAddress") : "SSH", rdp ? rdpAddress : ssh],
  ] as const;
  const ready = (info.region === "EU" || info.region === "US") && entry?.status === "ready" && entry.until > Date.now() ? entry : undefined;
  const visible = ready && ready.until === revealedUntil;
  const label = t("account.mailPassword");
  function copyText() {
    const lines = fields.flatMap(([name, value, note]) => value ? [`${name}: ${value}${note ? ` (${note})` : ""}`] : []);
    if (ready) lines.push(`${label}: ${ready.password.secret}`);
    return lines.join("\n");
  }
  return (
    <section className="mb-4 rounded-xl border border-border bg-muted/30 p-3 text-sm">
      <div className="flex flex-wrap items-center gap-2 mb-2">
        <Server className="size-4 text-primary" />
        <span className="font-semibold">{t("account.mailInstall")}</span>
        <Chip tone="info">{info.kind === "vps" ? "VPS" : t("account.mailDedicated")}</Chip>
        {info.region && <Chip>{info.region}</Chip>}
        {(ready || fields.some(([, value]) => value)) && (
          <CopyValue label={t(ready ? "account.mailCopySecret" : "account.mailCopyAll")} value={copyText} until={ready?.until} />
        )}
      </div>
      {fields.map(([name, value, note]) => value && (
        <div className="flex items-center gap-2" key={name}>
          <span className="w-20 shrink-0 text-xs text-muted-foreground">{name}</span>
          <div className="flex-1 [overflow-wrap:anywhere]">
            <code>{value}</code>
            {note && <span className="ml-2 text-xs text-muted-foreground">({note})</span>}
          </div>
          <CopyValue label={name} value={value} />
        </div>
      ))}
      <div className="mt-2 border-t border-border pt-3" aria-live="polite">
        {rdp && info.kind === "vps" && (
          <p className="mb-2 text-xs text-muted-foreground">{t("account.mailWindowsSetup")}</p>
        )}
        {info.region === "CA" ? <p className="text-xs text-muted-foreground">{t("account.mailCALink")}</p> : !info.region ? (
          !(rdp && info.kind === "vps") && <p className="text-xs text-muted-foreground">{t("account.mailNoLink")}</p>
        ) : ready ? (
          <>
            <div className="flex items-center gap-2">
              <span className="w-20 shrink-0 text-xs text-muted-foreground">{label}</span>
              <code className="min-w-0 flex-1 whitespace-pre-wrap [overflow-wrap:anywhere]">{visible ? ready.password.secret : "••••••••"}</code>
              <Button size="icon" variant="ghost" className="h-8 w-8 shrink-0" aria-label={t(visible ? "account.mailHide" : "account.mailShow")} onClick={() => setRevealedUntil(visible ? undefined : ready.until)}>
                {visible ? <EyeOff /> : <Eye />}
              </Button>
              <CopyValue label={label} value={ready.password.secret} until={ready.until} />
            </div>
            <p className="text-xs text-muted-foreground mt-1">{t("account.mailExpires", { time: fmtDateTime(ready.password.expiration) })}</p>
            <p className="text-xs text-muted-foreground mt-1">{t("account.mailCacheUntil", { time: fmtPattern(ready.until, "yyyy-MM-dd HH:mm:ss") })}</p>
          </>
        ) : entry?.status === "expired" ? <p className="text-xs text-warning">{t("account.mailExpired")}</p> : (
          <>
            <Button size="sm" disabled={entry?.status === "loading"} onClick={retrieve}>
              <KeyRound />{t(entry?.status === "loading" ? "common.loading" : "account.mailRetrieve")}
            </Button>
            <p className="mt-2 text-xs text-muted-foreground">{t(entry?.status === "failed" ? entry.message : "account.mailHint")}</p>
          </>
        )}
      </div>
    </section>
  );
}
