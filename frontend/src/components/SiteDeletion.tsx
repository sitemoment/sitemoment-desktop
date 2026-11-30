import { api } from "../api";
import type { Site } from "../types";
import { useConfirmation } from "./ConfirmDialog";

export function useSiteDeletion(onChanged: (removedId?: number) => void | Promise<void>) {
  const [confirm, dialog] = useConfirmation();
  const remove = (site: Site) =>
    confirm({
      title: `删除站点 ${site.host}`,
      confirmLabel: "删除站点及本地数据",
      description: (
        <>
          <p>将永久删除这台电脑上的以下内容，无法撤销：</p>
          <ul>
            <li>此站点的全部数据源绑定、同步数据及同步记录</li>
            <li>关键词及已获取的指标、备注</li>
            <li>Agent 会话、消息及工具调用记录</li>
            <li>体检记录、问题及页面、任务、报告和站点通知</li>
            <li>系统钥匙串中的产品 token</li>
          </ul>
          <p>Google 账号、Bing key 和其他站点保留；已导出的文件不受影响。这个站点的标签也会关闭。</p>
        </>
      ),
      action: async () => {
        await api.removeSite(site.id);
        await onChanged(site.id);
      },
    });
  return [remove, dialog] as const;
}
