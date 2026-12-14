import { useId } from "react";
import { useTranslation } from "react-i18next";
import { ChevronDown, RefreshCw } from "lucide-react";
import { StatusDot } from "@/components/common/StatusDot";
import { Checkbox } from "@/components/ui/checkbox";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import type { MonitorDC } from "@/lib/monitor-datacenters";

// [] 表示监控全部。换型号时，原先限定了机房的订阅不能自动扩大下单范围。
export function resetDatacenterScope(previous: string[] | null) {
  return previous?.length === 0 ? previous : null;
}

export function MonitorDatacenterPicker({
  options, value, onChange, loading, onRetry, placeholder, failed, monitoredSystems,
}: {
  options: MonitorDC[];
  value: string[] | null;
  onChange: (codes: string[]) => void;
  loading: boolean;
  onRetry: () => void;
  placeholder?: string;
  failed: boolean;
  monitoredSystems?: ("Linux" | "Windows")[];
}) {
  const { t } = useTranslation();
  const id = useId();
  const catalog = new Map(options.map((dc) => [dc.value.toUpperCase(), dc]));
  for (const dc of options) {
    if (dc.alias) catalog.set(dc.alias.toUpperCase(), dc);
  }
  // 兼容手填的旧码和 VPS 的 code/datacenter 双命名。目录变化不能清空旧限制。
  const checked = new Set((value ?? []).map((code) => catalog.get(code.toUpperCase())?.value ?? code));
  const missing: MonitorDC[] = [...checked].filter((c) => !catalog.has(c.toUpperCase())).map((value) => ({ value, label: value }));
  const all = t("monitor.row.allDcs");
  const label = t("monitor.dialog.dcLabel");
  const summary = [...checked].map((code) => catalog.get(code.toUpperCase())?.label ?? code).join(t("monitor.dialog.dcSep"));
  const empty = !options.length && loading ? t("monitor.dialog.dcLoading") : value === null ? t("monitor.dialog.dcReselect") : all;
  const available = options.filter((dc) => dc.available).length;
  const known = options.every((dc) => dc.available !== undefined);
  const retry = !placeholder && !loading && (failed || !options.length);
  const systemSummary = monitoredSystems?.map((system) => {
    const count = options.filter((dc) => dc.systems?.[system]).length;
    const unknown = options.some((dc) => dc.systems?.[system] === undefined);
    return `${system} ${unknown ? "—" : `${count}/${options.length}`}`;
  }).join(" · ");

  return (
    <div>
      <div className="mb-1.5 flex items-center justify-between gap-2 text-xs text-muted-foreground">
        <label htmlFor={id} className="font-medium">{label}</label>
        {!placeholder && options.length > 0 && (
          <button type="button" className="flex items-center gap-1 hover:text-foreground" onClick={onRetry} disabled={loading} title={t("common.refresh")}>
            {systemSummary || (known ? t("servers.detail.dcSummary", { ok: available, total: options.length, pct: Math.round(available * 100 / options.length) })
              : loading ? t("monitor.dialog.dcLoading") : t("servers.detail.stockUnknown"))}
            <RefreshCw className={`h-3 w-3 ${loading ? "animate-spin" : ""}`} />
          </button>
        )}
      </div>
      <Popover modal>
        <PopoverTrigger asChild>
          <button
            id={id}
            type="button"
            disabled={!!placeholder || (!options.length && value !== null)}
            className="flex min-h-10 sm:min-h-9 w-full items-center justify-between gap-2 rounded-md border border-input bg-card px-3 py-2 text-left text-base sm:text-sm focus:outline-none focus:ring-2 focus:ring-ring disabled:cursor-not-allowed disabled:opacity-50"
          >
            <span className="break-all">{placeholder || summary || empty}</span>
            <ChevronDown className="h-4 w-4 shrink-0 opacity-50" />
          </button>
        </PopoverTrigger>
        <PopoverContent aria-label={label} className="w-[var(--radix-popover-trigger-width)] p-2">
          <label className="flex cursor-pointer items-center gap-2.5 rounded-md px-2 py-2 text-sm hover:bg-muted">
            <Checkbox checked={value?.length === 0} onCheckedChange={() => onChange([])} />
            {all}
          </label>
          <div className="mt-1 grid grid-cols-[repeat(auto-fit,minmax(min(100%,170px),1fr))] gap-1.5">
            {[...options, ...missing].map((dc) => {
              const selected = checked.has(dc.value);
              const status = dc.available === undefined ? t("servers.detail.stockUnknown")
                : dc.available ? t("monitor.history.available") : t("monitor.history.unavailable");
              return (
                <button
                  type="button"
                  key={dc.value}
                  aria-pressed={selected}
                  className={`flex items-center justify-between gap-2 rounded-xl border px-3 py-2 text-left transition-colors ${selected
                    ? "border-foreground bg-foreground text-background" : "border-border hover:bg-secondary/50"}`}
                  onClick={() => {
                    const next = new Set(checked);
                    if (selected) next.delete(dc.value);
                    else next.add(dc.value);
                    onChange([...next]);
                  }}
                >
                  <span className="min-w-0 flex-1">
                    <span className="block break-all font-mono text-xs font-bold">{dc.label}</span>
                    <span className={`block text-[11px] ${selected ? "text-background/70" : "text-muted-foreground"}`}>
                      {catalog.has(dc.value.toUpperCase()) ? dc.location : t("monitor.dialog.dcMissing")}
                    </span>
                    {dc.systems && (
                      <span className="mt-1.5 flex flex-wrap gap-x-3 gap-y-1 text-[11px]">
                        {(["Linux", "Windows"] as const).map((system) => {
                          const stock = dc.systems?.[system];
                          return (
                            <span key={system} className="inline-flex items-center gap-1">
                              {system}
                              <StatusDot tone={stock === undefined ? "muted" : stock ? "success" : "danger"} />
                              {stock === undefined ? t("servers.detail.stockUnknown") : stock ? t("monitor.history.available") : t("monitor.history.unavailable")}
                            </span>
                          );
                        })}
                      </span>
                    )}
                  </span>
                  {!dc.systems && (
                    <span title={status} className="flex shrink-0 items-center">
                      <StatusDot tone={dc.available === undefined ? "muted" : dc.available ? "success" : "danger"} />
                      <span className="sr-only">{status}</span>
                    </span>
                  )}
                </button>
              );
            })}
          </div>
        </PopoverContent>
      </Popover>
      {retry && (
        <p className="mt-1 text-xs text-muted-foreground">
          {options.length ? t("servers.detail.stockUnknown") : t("monitor.dialog.dcUnavailable")}{" "}
          <button type="button" className="underline underline-offset-2" onClick={onRetry}>
            {t("common.retry")}
          </button>
        </p>
      )}
    </div>
  );
}
