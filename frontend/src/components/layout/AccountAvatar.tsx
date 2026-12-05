export function AccountAvatar({ name, large = false }: { name: string; large?: boolean }) {
  const words = name.trim().split(/\s+/);
  const initials = words.length > 1
    ? words.slice(0, 2).map(word => Array.from(word)[0]).join('')
    : Array.from(words[0] || '?').slice(0, 2).join('');

  return (
    <span aria-hidden="true" className={large ? 'account-avatar account-avatar-large' : 'account-avatar'}>
      {initials.toUpperCase()}
    </span>
  );
}
