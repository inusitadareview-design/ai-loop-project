import { render, screen } from '@testing-library/react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import ScheduleArea from './ScheduleArea'

const mockGetScheduleStatus = vi.fn()

vi.mock('../hooks/useAPI', () => ({
  useAPI: () => ({
    getScheduleStatus: mockGetScheduleStatus,
    updatePipelineSchedule: vi.fn(),
  }),
}))

// CronJobManager also calls getScheduleStatus internally
// We need to handle both calls
let callCount = 0

describe('ScheduleArea', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    callCount = 0
    mockGetScheduleStatus.mockImplementation(() => {
      callCount++
      return Promise.resolve({
        enabled: callCount % 2 === 1 ? false : true, // First call (ScheduleArea) returns off, second (CronJobManager) returns on
        timezone: 'America/Sao_Paulo',
        pipelines: [],
      })
    })
  })

  it('shows OFF banner when scheduler is disabled globally', async () => {
    // Both ScheduleArea and CronJobManager call getScheduleStatus
    mockGetScheduleStatus.mockResolvedValue({
      enabled: false,
      timezone: 'America/Sao_Paulo',
      pipelines: [],
    })
    render(<ScheduleArea />)
    expect(await screen.findByText('Scheduler is OFF')).toBeInTheDocument()
    expect(screen.getByText(/No scheduled runs will fire/)).toBeInTheDocument()
  })

  it('shows ON banner when scheduler is enabled globally', async () => {
    mockGetScheduleStatus.mockResolvedValue({
      enabled: true,
      timezone: 'America/Sao_Paulo',
      pipelines: [],
    })
    render(<ScheduleArea />)
    expect(await screen.findByText('Scheduler is ON')).toBeInTheDocument()
    expect(screen.getByText(/Scheduled pipelines will fire/)).toBeInTheDocument()
  })

  it('shows error state with retry button', async () => {
    mockGetScheduleStatus.mockRejectedValue(new Error('Connection refused'))
    render(<ScheduleArea />)
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeInTheDocument()
    expect(screen.getByText('Connection refused')).toBeInTheDocument()
  })
})
