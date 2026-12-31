import { useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Select, Typography } from '@douyinfe/semi-ui';
import { api, type NetworkInterfaceInfo } from '../lib/api';

const { Text } = Typography;

export interface NetworkInterfaceSelectProps {
  value: string;
  onChange: (value: string) => void;
  disabled?: boolean;
  compact?: boolean;
}

function formatInterfaceLabel(iface: NetworkInterfaceInfo): string {
  const parts: string[] = [iface.name];
  if (iface.addrs && iface.addrs.length > 0) {
    parts.push(iface.addrs[0]);
  }
  const tags: string[] = [];
  if (!iface.up) tags.push('未启用');
  if (iface.is_virtual) tags.push('虚拟');
  if (tags.length > 0) {
    parts.push(tags.join('/'));
  }
  return parts.length > 1 ? `${parts[0]} (${parts.slice(1).join(' · ')})` : parts[0];
}

export default function NetworkInterfaceSelect({
  value,
  onChange,
  disabled,
  compact,
}: NetworkInterfaceSelectProps) {
  const { data, isLoading } = useQuery({
    queryKey: ['system', 'network-interfaces'],
    queryFn: ({ signal }) => api.listNetworkInterfaces(signal),
    staleTime: 30_000,
  });

  const interfaces = data?.interfaces ?? [];
  const options = useMemo(() => {
    const list: Array<{ value: string; label: string }> = [
      { value: '', label: '跟随系统默认路由' },
    ];
    const seen = new Set<string>(['']);
    for (const iface of interfaces) {
      if (!iface.name || seen.has(iface.name)) continue;
      seen.add(iface.name);
      list.push({ value: iface.name, label: formatInterfaceLabel(iface) });
    }
    const trimmed = value.trim();
    if (trimmed && !seen.has(trimmed)) {
      list.push({ value: trimmed, label: `${trimmed} (当前未检测到)` });
    }
    return list;
  }, [interfaces, value]);

  return (
    <>
      <Select
        size={compact ? 'small' : 'default'}
        style={{ width: '100%' }}
        loading={isLoading}
        disabled={disabled}
        value={value}
        optionList={options}
        onChange={(v) => onChange(String(v ?? ''))}
        placeholder="跟随系统默认路由"
      />
      <Text size="small" type="tertiary">
        多网口/多宽带环境下可将此任务的同步流量绑定到指定出口网卡（需该网卡已配置有效网关；若连接使用了本机代理则自动忽略网卡绑定）。
      </Text>
    </>
  );
}
