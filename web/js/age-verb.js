// How to say that somebody reaches an age in a year, as the dialogs that depend on it do ("Cumplió
// 35 años en 2024", "Cumplirá 36 años en 2026"): "cumplió" for a year before this one, "cumplirá"
// for a later one or this one if the birthday has not come yet, "ha cumplido" for this one once it
// has come (or it is today). `birthMonthDay` is the birthday as 'MM-DD'; unknown, this year reads
// as already reached.
export function ageVerb(year, birthMonthDay) {
  const today = new Date();
  const thisYear = today.getFullYear();
  if (year < thisYear) return 'cumplió';
  if (year > thisYear) return 'cumplirá';
  const todayMonthDay = `${String(today.getMonth() + 1).padStart(2, '0')}-${String(today.getDate()).padStart(2, '0')}`;
  return birthMonthDay > todayMonthDay ? 'cumplirá' : 'ha cumplido';
}
