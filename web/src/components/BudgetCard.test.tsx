import { render, screen, fireEvent, act } from '@testing-library/react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import BudgetCard from './BudgetCard'

const { mockGetBudget } = vi.hoisted(() => ({
  mockGetBudget: vi.fn(),
}))

vi.mock('../hooks/useAPI', () => ({
  useAPI: () => ({ getBudget: mockGetBudget }),
}))

const budget = (limit: number, spent: number) => ({
  daily_limit_usd: limit,
  spent_usd: spent,
  remaining_usd: Math.max(0, limit - spent),
})

describe('BudgetCard', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockGetBudget.mockResolvedValue(budget(10, 2))
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('shows the loading state before data arrives', () => {
    mockGetBudget.mockReturnValue(new Promise(() => {}))
    render(<BudgetCard />)
    expect(screen.getByText('Loading budget...')).toBeInTheDocument()
  })

  it('renders the three KPI values formatted as USD', async () => {
    render(<BudgetCard />)
    expect(await screen.findByText('$10.00')).toBeInTheDocument()
    expect(screen.getByText('$2.00')).toBeInTheDocument()
    expect(screen.getByText('$8.00')).toBeInTheDocument()
  })

  it('exposes usage through an accessible progressbar', async () => {
    render(<BudgetCard />)
    const gauge = await screen.findByRole('progressbar', { name: 'Daily budget usage' })
    expect(gauge).toHaveAttribute('aria-valuenow', '20')
    expect(gauge).toHaveAttribute('aria-valuemin', '0')
    expect(gauge).toHaveAttribute('aria-valuemax', '100')
    expect(gauge).toHaveAttribute('aria-valuetext', '20.0% of daily budget used')
  })

  it('drives the gauge arc from the usage percentage', async () => {
    render(<BudgetCard />)
    const gauge = await screen.findByRole('progressbar')
    expect(gauge.querySelector('.budget-gauge-value'))
      .toHaveAttribute('stroke-dashoffset', '80')
  })

  it('clamps usage above 100% and marks it critical', async () => {
    mockGetBudget.mockResolvedValue(budget(10, 15))
    render(<BudgetCard />)
    const gauge = await screen.findByRole('progressbar')
    expect(gauge).toHaveAttribute('aria-valuenow', '100')
    expect(gauge).toHaveClass('budget-gauge--critical')
    expect(gauge.querySelector('.budget-gauge-value'))
      .toHaveAttribute('stroke-dashoffset', '0')
  })

  it('treats a zero daily limit as 0% without dividing by zero', async () => {
    mockGetBudget.mockResolvedValue(budget(0, 0))
    render(<BudgetCard />)
    const gauge = await screen.findByRole('progressbar')
    expect(gauge).toHaveAttribute('aria-valuenow', '0')
    expect(gauge).toHaveClass('budget-gauge--safe')
    expect(screen.getByText('0.0% of daily budget used')).toBeInTheDocument()
  })

  it('stays safe below the caution threshold', async () => {
    mockGetBudget.mockResolvedValue(budget(100, 49))
    render(<BudgetCard />)
    expect(await screen.findByRole('progressbar')).toHaveClass('budget-gauge--safe')
  })

  it('turns caution at exactly the 50% threshold', async () => {
    mockGetBudget.mockResolvedValue(budget(100, 50))
    render(<BudgetCard />)
    expect(await screen.findByRole('progressbar')).toHaveClass('budget-gauge--caution')
  })

  it('turns critical at exactly the 90% threshold', async () => {
    mockGetBudget.mockResolvedValue(budget(100, 90))
    render(<BudgetCard />)
    expect(await screen.findByRole('progressbar')).toHaveClass('budget-gauge--critical')
  })

  it('marks both classification thresholds on the arc', async () => {
    render(<BudgetCard />)
    const gauge = await screen.findByRole('progressbar')
    expect(gauge.querySelectorAll('.budget-gauge-tick')).toHaveLength(2)
  })

  it('shows the error state and retries on demand', async () => {
    mockGetBudget.mockRejectedValueOnce(new Error('budget endpoint down'))
    render(<BudgetCard />)
    expect(await screen.findByText('budget endpoint down')).toBeInTheDocument()

    mockGetBudget.mockResolvedValue(budget(10, 2))
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByText('$10.00')).toBeInTheDocument()
  })

  it('stops polling after unmount', async () => {
    vi.useFakeTimers()
    const { unmount } = render(<BudgetCard />)

    // Flush the initial fetch inside act so no state update escapes it.
    await act(async () => {
      await Promise.resolve()
      await Promise.resolve()
    })
    expect(mockGetBudget).toHaveBeenCalledTimes(1)

    unmount()
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000)
    })
    expect(mockGetBudget).toHaveBeenCalledTimes(1)
  })

  // --- Regression: partial API payloads must never produce NaN (G5.1) ---

  it('renders 0% when the API omits spent_usd', async () => {
    mockGetBudget.mockResolvedValue({ daily_limit_usd: 10 })
    render(<BudgetCard />)
    const gauge = await screen.findByRole('progressbar')
    expect(gauge).toHaveAttribute('aria-valuenow', '0')
    expect(gauge.querySelector('.budget-gauge-value'))
      .toHaveAttribute('stroke-dashoffset', '100')
    expect(screen.getByText('0.0% of daily budget used')).toBeInTheDocument()
  })

  it('renders 0% when the API omits daily_limit_usd', async () => {
    mockGetBudget.mockResolvedValue({ spent_usd: 3 })
    render(<BudgetCard />)
    const gauge = await screen.findByRole('progressbar')
    expect(gauge).toHaveAttribute('aria-valuenow', '0')
    expect(gauge).toHaveClass('budget-gauge--safe')
  })

  it('never leaks NaN into the arc, the numerals or the footer', async () => {
    mockGetBudget.mockResolvedValue({})
    render(<BudgetCard />)
    const gauge = await screen.findByRole('progressbar')
    expect(gauge.querySelector('.budget-gauge-value'))
      .toHaveAttribute('stroke-dashoffset', '100')
    expect(screen.queryByText(/NaN/)).not.toBeInTheDocument()
  })
})