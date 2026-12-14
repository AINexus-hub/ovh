import { isOrderable } from "@/lib/availability";
import { apiDatacenterCode, datacentersForPlan, lookupDcStatus, OVH_DATACENTERS } from "@/lib/datacenters";
import type { ServerPlan } from "@/hooks/use-servers";

export interface MonitorDC {
  value: string; // 后端监控用的原码，不能用显示别名代替
  label: string;
  location?: string;
  available?: boolean;
  systems?: Record<"Linux" | "Windows", boolean | undefined>;
  alias?: string;
}

export interface VPSStock {
  datacenter: string;
  code?: string;
  status?: string;
  linuxStatus?: string;
  windowsStatus?: string;
}

// 与服务器列表相同：库存按型号聚合后覆盖目录。不在目录且没有库存记录时，不猜测机房。
export function serverMonitorDcs(server: ServerPlan | undefined, live: Record<string, string>): MonitorDC[] {
  const stock: Record<string, string> = {};
  for (const dc of server?.datacenters ?? []) {
    const key = dc.datacenter?.trim().toLowerCase();
    if (key && !isOrderable(stock[key])) stock[key] = dc.availability || "unknown";
  }
  Object.assign(stock, live);
  if (!Object.keys(stock).length) return [];
  return datacentersForPlan({ plan: stock }, "plan").map((dc) => {
    const status = lookupDcStatus(live, dc);
    return {
      value: apiDatacenterCode(dc.code),
      label: dc.code.toUpperCase(),
      location: dc.region === "—" ? undefined : `${dc.region} · ${dc.name}`,
      available: isOrderable(status) ? true : status === "unavailable" || status === "comingSoon" ? false : undefined,
    };
  });
}

// VPS 的销售代码与独服不同。这里只翻译位置，不用地名表决定哪些机房能选。
const vpsLocations: Record<string, string> = {
  "US-WEST-OR": "美国西部 · 希尔斯伯勒",
  "US-EAST-VA": "美国东部 · 文特希尔",
  "US-EAST-LZ-ATL": "美国 · 亚特兰大",
  "US-EAST-LZ-DAL": "美国 · 达拉斯",
  "US-EAST-LZ-MIA": "美国 · 迈阿密",
  "US-EAST-LZ-NYC": "美国 · 纽约",
  "US-WEST-LZ-DEN": "美国 · 丹佛",
  "US-WEST-LZ-LAX": "美国 · 洛杉矶",
  "US-WEST-LZ-PAO": "美国 · 帕洛阿尔托",
  "US-WEST-LZ-SEA": "美国 · 西雅图",
  DE: "德国 · 林堡",
  UK: "英国 · 埃里斯",
  "EU-WEST-RBX": "法国 · 鲁贝",
  "EU-SOUTH-MIL": "意大利 · 米兰",
  "EU-CENTRAL-LZ-PRG": "捷克 · 布拉格",
  "EU-CENTRAL-LZ-SOF": "保加利亚 · 索非亚",
  "EU-NORTH-LZ-STO": "瑞典 · 斯德哥尔摩",
  "EU-SOUTH-LZ-MAD": "西班牙 · 马德里",
  "EU-WEST-LZ-AMS": "荷兰 · 阿姆斯特丹",
  "EU-WEST-LZ-BRU": "比利时 · 布鲁塞尔",
  "EU-WEST-LZ-DLN": "爱尔兰 · 都柏林",
  "EU-WEST-LZ-MRS": "法国 · 马赛",
  "EU-WEST-LZ-VIE": "奥地利 · 维也纳",
  "EU-WEST-LZ-ZRH": "瑞士 · 苏黎世",
};

export function isLocalZone(planCode: string) {
  return /\.LZ(?:-|$)/i.test(planCode);
}

export function imageFamily(image: string) {
  return /^windows/i.test(image.trim()) ? "Windows" : "Linux";
}

function vpsAvailable(status?: string) {
  if (status === "available") return true;
  if (["out-of-stock", "out-of-stock-preorder-allowed", "unavailable"].includes(status ?? "")) return false;
  return undefined;
}

export function vpsMonitorDcs(catalog: string[] | undefined, live: VPSStock[], linux: boolean, windows: boolean, image = ""): MonitorDC[] {
  const rows = new Map<string, VPSStock>();
  for (const row of live) {
    const key = (row.datacenter || row.code)?.trim().toUpperCase();
    if (key) rows.set(key, row);
  }
  // 库存接口可能返回同系列其他地区的机房，优先以该销售套餐的目录范围为准。
  const codes = catalog?.length ? catalog : [...rows.keys()];
  return [...new Set(codes.map((c) => c.trim().toUpperCase()).filter(Boolean))].map((value) => {
    const row = rows.get(value);
    // 综合有货可能只是 Windows 有货。缺少分系统数据时，不能用综合状态替代。
    const systems = { Linux: vpsAvailable(row?.linuxStatus), Windows: vpsAvailable(row?.windowsStatus) };
    if (image && systems[imageFamily(image)]) systems[imageFamily(image)] = vpsAvailable(row?.status);
    const monitored = [linux && systems.Linux, windows && systems.Windows];
    const known = OVH_DATACENTERS.find((dc) => apiDatacenterCode(dc.code) === value.toLowerCase());
    return {
      value, label: value, alias: row?.code,
      location: vpsLocations[value] ?? (known ? `${known.region} · ${known.name}` : undefined),
      systems,
      available: monitored.includes(true) ? true : monitored.includes(undefined) || (!linux && !windows) ? undefined : false,
    };
  });
}
