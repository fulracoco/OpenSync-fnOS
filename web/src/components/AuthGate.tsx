import React, { createContext, useCallback, useContext, useEffect, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Banner, Button, Card, Input, Modal, Spin, Typography } from '@douyinfe/semi-ui';
import { IconKey, IconLock, IconUser } from '@douyinfe/semi-icons';
import { api, type AuthStatus, UNAUTHORIZED_EVENT } from '../lib/api';
import { notify } from '../lib/notify';

const { Title, Text } = Typography;

interface StandaloneAuthContextValue {
  standalone: boolean;
  username: string;
  logout: () => Promise<void>;
  openChangePassword: () => void;
}

const StandaloneAuthContext = createContext<StandaloneAuthContextValue>({
  standalone: false,
  username: '',
  logout: async () => undefined,
  openChangePassword: () => undefined,
});

export function useStandaloneAuth(): StandaloneAuthContextValue {
  return useContext(StandaloneAuthContext);
}

export default function AuthGate({ children }: { children: React.ReactNode }) {
  const queryClient = useQueryClient();
  const [status, setStatus] = useState<AuthStatus | null>(null);
  const [loadError, setLoadError] = useState<string>('');
  const [username, setUsername] = useState('admin');
  const [password, setPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [formError, setFormError] = useState('');

  const [changePwdOpen, setChangePwdOpen] = useState(false);
  const [currentPwd, setCurrentPwd] = useState('');
  const [newPwd, setNewPwd] = useState('');
  const [confirmNewPwd, setConfirmNewPwd] = useState('');
  const [changePwdSubmitting, setChangePwdSubmitting] = useState(false);
  const [changePwdError, setChangePwdError] = useState('');

  const refreshStatus = useCallback(async () => {
    setLoadError('');
    try {
      const res = await api.auth.status();
      setStatus(res);
      if (res.username) {
        setUsername(res.username);
      }
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : '无法连接服务，请稍后重试');
    }
  }, []);

  useEffect(() => {
    void refreshStatus();
  }, [refreshStatus]);

  useEffect(() => {
    const onUnauthorized = () => {
      setStatus((prev) =>
        prev?.standalone
          ? { ...prev, authenticated: false }
          : { standalone: true, authenticated: false, needs_setup: false, username: '' },
      );
      setPassword('');
      setFormError('登录状态已失效，请重新登录');
    };
    window.addEventListener(UNAUTHORIZED_EVENT, onUnauthorized);
    return () => window.removeEventListener(UNAUTHORIZED_EVENT, onUnauthorized);
  }, []);

  const handleLogout = useCallback(async () => {
    try {
      await api.auth.logout();
    } catch {
      // Clear local session state even if network request fails.
    }
    queryClient.clear();
    setPassword('');
    setFormError('');
    setStatus((prev) => (prev ? { ...prev, authenticated: false } : prev));
  }, [queryClient]);

  const handleSetup = async (e: React.FormEvent) => {
    e.preventDefault();
    setFormError('');
    if (password.length < 8) {
      setFormError('管理员密码至少需要 8 位字符');
      return;
    }
    if (password !== confirmPassword) {
      setFormError('两次输入的密码不一致');
      return;
    }
    setSubmitting(true);
    try {
      const res = await api.auth.setup({ username: username.trim() || 'admin', password });
      setPassword('');
      setConfirmPassword('');
      queryClient.clear();
      setStatus({
        standalone: true,
        authenticated: res.authenticated,
        needs_setup: false,
        username: res.username,
      });
      notify.success('管理员密码已初始化');
    } catch (err) {
      setFormError(err instanceof Error ? err.message : '初始化失败');
    } finally {
      setSubmitting(false);
    }
  };

  const handleLogin = async (e: React.FormEvent) => {
    e.preventDefault();
    setFormError('');
    if (!password) {
      setFormError('请输入管理员密码');
      return;
    }
    setSubmitting(true);
    try {
      const res = await api.auth.login({ username: username.trim() || 'admin', password });
      setPassword('');
      queryClient.clear();
      setStatus({
        standalone: true,
        authenticated: res.authenticated,
        needs_setup: false,
        username: res.username,
      });
    } catch (err) {
      setFormError(err instanceof Error ? err.message : '登录失败');
    } finally {
      setSubmitting(false);
    }
  };

  const handleChangePassword = async () => {
    setChangePwdError('');
    if (!currentPwd) {
      setChangePwdError('请输入当前管理员密码');
      return;
    }
    if (newPwd.length < 8) {
      setChangePwdError('新密码至少需要 8 位字符');
      return;
    }
    if (newPwd !== confirmNewPwd) {
      setChangePwdError('两次输入的新密码不一致');
      return;
    }
    setChangePwdSubmitting(true);
    try {
      await api.auth.changePassword({ current_password: currentPwd, new_password: newPwd });
      setChangePwdOpen(false);
      setCurrentPwd('');
      setNewPwd('');
      setConfirmNewPwd('');
      notify.success('管理员密码已更新，其他设备会话已失效');
    } catch (err) {
      setChangePwdError(err instanceof Error ? err.message : '修改密码失败');
    } finally {
      setChangePwdSubmitting(false);
    }
  };

  if (!status) {
    return (
      <div
        style={{
          minHeight: '100vh',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          backgroundColor: 'var(--semi-color-bg-0)',
          padding: 24,
        }}
      >
        {loadError ? (
          <Card style={{ width: '100%', maxWidth: 400, textAlign: 'center' }}>
            <Title heading={5} style={{ marginBottom: 8 }}>无法连接 OpenSync</Title>
            <Text type="tertiary" style={{ display: 'block', marginBottom: 16 }}>{loadError}</Text>
            <Button theme="solid" type="primary" onClick={() => void refreshStatus()}>
              重试
            </Button>
          </Card>
        ) : (
          <Spin size="large" tip="正在加载 OpenSync..." />
        )}
      </div>
    );
  }

  if (status.standalone && !status.authenticated) {
    const isSetup = status.needs_setup;
    return (
      <div
        style={{
          minHeight: '100vh',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          backgroundColor: 'var(--semi-color-bg-0)',
          padding: 24,
        }}
      >
        <Card style={{ width: '100%', maxWidth: 400 }} shadows="hover">
          <div style={{ textAlign: 'center', marginBottom: 24 }}>
            <div
              style={{
                width: 48,
                height: 48,
                borderRadius: 12,
                background: 'var(--semi-color-primary-light-default)',
                color: 'var(--semi-color-primary)',
                display: 'inline-flex',
                alignItems: 'center',
                justifyContent: 'center',
                marginBottom: 12,
              }}
            >
              <IconLock size="extra-large" />
            </div>
            <Title heading={4} style={{ marginBottom: 4 }}>
              {isSetup ? '初始化 OpenSync 管理员' : '登录 OpenSync'}
            </Title>
            <Text type="tertiary" size="small">
              {isSetup
                ? '首次启动独立模式，请设置管理员账号与密码（至少 8 位）'
                : '请输入管理员账号与密码以访问控制台'}
            </Text>
          </div>

          {formError && (
            <Banner
              type="danger"
              description={formError}
              closeIcon={null}
              style={{ marginBottom: 16, borderRadius: 6 }}
            />
          )}

          <form onSubmit={(e) => void (isSetup ? handleSetup(e) : handleLogin(e))}>
            <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              <Input
                prefix={<IconUser />}
                placeholder="管理员用户名（默认 admin）"
                value={username}
                onChange={setUsername}
                autoComplete="username"
                size="large"
              />
              <Input
                prefix={<IconKey />}
                mode="password"
                placeholder={isSetup ? '设置管理员密码（至少 8 位）' : '管理员密码'}
                value={password}
                onChange={setPassword}
                autoComplete={isSetup ? 'new-password' : 'current-password'}
                autoFocus
                size="large"
              />
              {isSetup && (
                <Input
                  prefix={<IconKey />}
                  mode="password"
                  placeholder="再次确认管理员密码"
                  value={confirmPassword}
                  onChange={setConfirmPassword}
                  autoComplete="new-password"
                  size="large"
                />
              )}
              <Button
                htmlType="submit"
                theme="solid"
                type="primary"
                size="large"
                block
                loading={submitting}
                style={{ marginTop: 8 }}
              >
                {isSetup ? '完成初始化并登录' : '登录'}
              </Button>
            </div>
          </form>
        </Card>
      </div>
    );
  }

  return (
    <StandaloneAuthContext.Provider
      value={{
        standalone: status.standalone,
        username: status.username,
        logout: handleLogout,
        openChangePassword: () => {
          setCurrentPwd('');
          setNewPwd('');
          setConfirmNewPwd('');
          setChangePwdError('');
          setChangePwdOpen(true);
        },
      }}
    >
      {children}
      <Modal
        title="修改管理员密码"
        visible={changePwdOpen}
        onOk={() => void handleChangePassword()}
        onCancel={() => setChangePwdOpen(false)}
        okText="保存新密码"
        cancelText="取消"
        confirmLoading={changePwdSubmitting}
        width={420}
      >
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          {changePwdError && (
            <Banner type="danger" description={changePwdError} closeIcon={null} style={{ borderRadius: 6 }} />
          )}
          <Input
            mode="password"
            placeholder="当前管理员密码"
            value={currentPwd}
            onChange={setCurrentPwd}
            autoComplete="current-password"
          />
          <Input
            mode="password"
            placeholder="新密码（至少 8 位）"
            value={newPwd}
            onChange={setNewPwd}
            autoComplete="new-password"
          />
          <Input
            mode="password"
            placeholder="再次确认新密码"
            value={confirmNewPwd}
            onChange={setConfirmNewPwd}
            autoComplete="new-password"
          />
        </div>
      </Modal>
    </StandaloneAuthContext.Provider>
  );
}
