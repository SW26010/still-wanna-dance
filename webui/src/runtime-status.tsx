import type { ComponentProps } from 'react';
import { Link } from '@fluentui/react-components';
import { bootstrap } from './bootstrap';
import { useApp } from './hooks';
import type { Status } from './types';
import { RecordDetails, StatusBadge } from './ui';

function describeStatus(
  stopped: boolean,
  status: Status | undefined,
  readError: string,
): [text: string, color: ComponentProps<typeof StatusBadge>['color']] {
  if (stopped) return ['未连接', 'informative'];
  if (bootstrap.recovery) return ['启动失败', 'danger'];
  if (readError) return [status ? '更新失败' : '读取失败', 'danger'];
  if (status?.storageError || status?.workError) return ['存储故障', 'danger'];
  if (status?.storageConfirmation) return ['待确认存储', 'warning'];
  return status ? ['已连接', 'success'] : ['连接中', 'brand'];
}

export function RuntimeStatus() {
  const {
    stopped,
    status: { data: status, error },
  } = useApp();
  const [text, color] = describeStatus(stopped, status, error);
  const badge = (
    <StatusBadge label="后台程序" color={color}>
      {text}
    </StatusBadge>
  );
  const showDetails =
    !bootstrap.recovery &&
    (error ||
      status?.storageConfirmation ||
      status?.storageError ||
      status?.workError);

  return (
    <div className="runtime-status">
      {showDetails ? (
        <RecordDetails
          title="后台状态"
          openOnHover
          trigger={
            <button
              type="button"
              className="status-badge-button"
              aria-label={`后台程序：${text}，查看详情`}
            >
              {badge}
            </button>
          }
        >
          {status?.storageConfirmation && (
            <>
              <p className="wrap">{status.storageConfirmation}</p>
              <Link href="#storage-settings">确认存储设置</Link>
            </>
          )}
          {error && (
            <>
              <p>无法读取程序状态，请检查 SWD 是否仍在运行。</p>
              {status && <p>当前显示上次状态。</p>}
            </>
          )}
          {status?.storageError && (
            <>
              <p>本地存储不可用，新的下载已停止。</p>
              <p>
                检查所选文件、磁盘空间和目录权限，修复后退出并重新启动 SWD。
              </p>
              <p className="wrap">首个错误：{status.storageError}</p>
            </>
          )}
          {status?.workError && (
            <>
              <p>
                临时视频缓存目录不可用，视频服务和下载无法启动。检查磁盘和目录权限，修复后退出并重新启动
                SWD；也可在下载与缓存设置中选择其他目录，保存后重启。
              </p>
              <p className="wrap">原因：{status.workError}</p>
            </>
          )}
        </RecordDetails>
      ) : (
        badge
      )}
    </div>
  );
}
