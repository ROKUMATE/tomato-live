// Prices come as JSON numbers with at most two decimals. Add them up in paise, or
// 0.1 + 0.2 shows.
const whole = new Intl.NumberFormat('en-IN', { maximumFractionDigits: 0 })
const exact = new Intl.NumberFormat('en-IN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })

export function rupees(amount: number, times = 1): string {
  const paise = Math.round(amount * 100) * times
  return `₹${(paise % 100 === 0 ? whole : exact).format(paise / 100)}`
}
