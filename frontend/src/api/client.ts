import axios, { type AxiosRequestConfig, type AxiosResponse } from 'axios'
import type { ApiEnvelope } from './types'

const client = axios.create({
  baseURL: '/api/admin',
  timeout: 30_000,
  withCredentials: true,
})

client.interceptors.response.use(
  (response) => response,
  (error) => {
    if (axios.isAxiosError(error) && error.response?.status === 401 && window.location.pathname !== '/login') {
      const returnTo = `${window.location.pathname}${window.location.search}`
      window.location.assign(`/login?returnTo=${encodeURIComponent(returnTo)}`)
    }
    return Promise.reject(error)
  },
)

export async function unwrapEnvelope<T>(request: Promise<AxiosResponse<ApiEnvelope<T>>>, fallbackMessage = '请求失败'): Promise<T> {
  try {
    const response = await request
    if (response.data.code !== 0) throw new Error(response.data.message || fallbackMessage)
    return response.data.data
  } catch (error) {
    if (axios.isAxiosError(error)) {
      throw new Error(error.response?.data?.message || error.message || '网络请求失败')
    }
    throw error
  }
}

export async function apiGet<T>(url: string, params?: Record<string, unknown>): Promise<T> {
  return unwrapEnvelope(client.get<ApiEnvelope<T>>(url, { params }))
}

export async function apiPost<T>(url: string, data?: unknown, config?: AxiosRequestConfig): Promise<T> {
  return unwrapEnvelope(client.post<ApiEnvelope<T>>(url, data, config))
}

export async function apiPut<T>(url: string, data?: unknown): Promise<T> {
  return unwrapEnvelope(client.put<ApiEnvelope<T>>(url, data))
}

export async function apiDelete<T>(url: string): Promise<T> {
  return unwrapEnvelope(client.delete<ApiEnvelope<T>>(url))
}
