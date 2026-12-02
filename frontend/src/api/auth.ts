import axios from 'axios'
import { unwrapEnvelope } from './client'
import type { AccountProfile, AccountUsageSummary, ApiEnvelope, AuthConfig, AuthUser } from './types'

const authClient = axios.create({
  baseURL: '/api/auth',
  timeout: 15_000,
  withCredentials: true,
})

export async function loadAuthConfig(): Promise<AuthConfig> {
  return unwrapEnvelope(authClient.get<ApiEnvelope<AuthConfig>>('/config'), '无法读取登录配置')
}

export async function loadCurrentUser(): Promise<AuthUser | null> {
  try {
    const response = await authClient.get<ApiEnvelope<AuthUser>>('/me')
    if (response.data.code !== 0) throw new Error(response.data.message || '无法读取登录状态')
    return response.data.data
  } catch (error) {
    if (axios.isAxiosError(error) && error.response?.status === 401) return null
    throw error
  }
}

export async function logout(): Promise<void> {
  await unwrapEnvelope(authClient.post<ApiEnvelope<Record<string, never>>>('/logout'), '退出登录失败')
}

export async function loadProfile(): Promise<AccountProfile> {
  return unwrapEnvelope(authClient.get<ApiEnvelope<AccountProfile>>('/profile'))
}

export async function updateProfile(input: Pick<AccountProfile, 'nickname' | 'email'>): Promise<AccountProfile> {
  return unwrapEnvelope(authClient.put<ApiEnvelope<AccountProfile>>('/profile', input))
}

export async function loadPersonalUsage(days = 30): Promise<AccountUsageSummary> {
  return unwrapEnvelope(authClient.get<ApiEnvelope<AccountUsageSummary>>('/usage', { params: { days } }))
}
