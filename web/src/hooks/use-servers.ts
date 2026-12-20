import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "@/lib/api";
import { qk } from "@/lib/query";
import { toast } from "sonner";
import { useAccounts, findAccountByID } from "@/hooks/use-accounts";
import { useActiveServerControlAccount } from "@/hooks/use-active-account";
import i18n from "@/i18n";
import { apiMessage } from "@/lib/api-error";

export interface ServerOption {
  label: string;
  value: string;
  family?: string;
}

export interface ServerPlan {
  prerelease?: boolean;
  planCode: string;
  name: string;
  description?: string;
  cpu: string;
  cpuCores?: number;
  cpuThreads?: number;
  memory: string;
  storage: string;
  bandwidth: string;
  vrackBandwidth: string;
  defaultOptions: ServerOption[];
  availableOptions: ServerOption[];
  /** 本次目录刷新没能读到该型号库存,机房列表沿用上一份缓存 */
  stockStale?: boolean;
  datacenters: {
    datacenter: string;
    dcName: string;
    region: string;
    availability: string;
    countryCode: string;
  }[];
}

/** 服务器目录（带可用性）,accountIdOverride 用于按任务的下单账户查询。
 *  - 2 小时内不会因为 mount / 切 tab / focus 重新请求；后端 ServerCache 也是 2 小时
 *  - 后端无定时刷新：只有访问时才检查缓存是否过期，过期才会调 OVH
 *  - forceRefresh()：仅刷新当前账户视角，保留其他地区缓存和本区失败时的兜底数据
 *  - isRefreshing = q.isRefetching：只在 refetch 期间为 true，跟首次加载 isLoading 严格分开
 */
/** 服务器目录实际使用的账户 ID:与 useServers 同一规则,供缓存徽章等配套组件复用。 */
export function useCatalogAccountId(accountIdOverride?: string): string {
  const [activeId] = useActiveServerControlAccount();
  const { data: accounts } = useAccounts();
  const requestedId = accountIdOverride ?? activeId;
  return findAccountByID(accounts, requestedId) ? requestedId : "";
}

export function useServers(showApiServers: boolean = true, accountIdOverride?: string) {
  const qc = useQueryClient();
  // 目录跟着当前账户走:后端 /api/servers 支持 ?account=,按该账户的 zone(子公司)+ endpoint
  // 取目录并单独分桶缓存。不传的话永远是默认账户的视角 —— 切到美区账户后,页面上的机型集合、
  // 机房状态、价格分别来自三个不同的账户/站点,互相对不上。
  // 只在这个 id 确实存在于账户列表里时才带上:后端对未知 account 直接 400,
  // 而 localStorage 里可能留着已删账户的 id,那会让整页变成一条红错。
  const [activeId] = useActiveServerControlAccount();
  const { data: accounts, isPending: accountsPending } = useAccounts();
  const requestedId = accountIdOverride ?? activeId;
  const accountId = findAccountByID(accounts, requestedId) ? requestedId : "";
  const key = qk.servers.list(showApiServers, accountId);
  const load = async (forceRefresh = false) => {
    const params = { showApiServers, account: accountId, forceRefresh: forceRefresh || undefined };
    const res = await api.get("/servers", { params });
    const raw = res.data?.servers ?? res.data;
    void qc.invalidateQueries({ queryKey: qk.settings.cacheInfo(accountId || undefined) });
    return (Array.isArray(raw) ? raw : []) as ServerPlan[];
  };
  const q = useQuery({
    queryKey: key,
    queryFn: () => load(),
    // 账户列表还没到手时不发请求:否则会先按默认视角拉一份完整目录,
    // 紧接着 key 变了再拉一次。等一下就好,这个查询本来就有 2 小时缓存。
    enabled: !accountsPending,
    staleTime: 2 * 60 * 60_000,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });

  const forceRefresh = async () => {
    if (accountsPending) return;
    // fetchQuery 合并同 key 的在途请求；错误由 q.isError 展示。
    await qc.fetchQuery({ queryKey: key, queryFn: () => load(true), staleTime: 0 }).catch(() => {});
  };

  return Object.assign(q, {
    forceRefresh,
    isRefreshing: q.isRefetching,
  });
}

/** 添加到监控订阅 */
export function useAddToMonitor() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (payload: {
      planCode: string;
      datacenters: string[];
      /** 只盯这套配置(addon planCode)。空 = 该机型底下所有配置组合 */
      options?: string[];
      serverName?: string;
      duration?: string;
    }) =>
      (await api.post("/monitor/subscriptions", { ...payload, notifyAvailable: true, notifyUnavailable: false })).data,
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: qk.monitor.list() });
      toast.success(i18n.t("hooksMsg.servers.monitorAdded"));
    },
    onError: (e: any) => toast.error(apiMessage(e)),
  });
}
