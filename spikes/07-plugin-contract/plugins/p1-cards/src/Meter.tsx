import styles from './styles.module.css';

export function Meter({ value }: { value: number }) {
  const level = value > 85 ? 'bad' : value > 65 ? 'warn' : 'ok';
  return (
    <div className={styles.meter} role="meter" aria-valuenow={value} aria-valuemin={0} aria-valuemax={100}>
      <div className={styles.meterFill} data-level={level} style={{ width: `${value}%` }} />
    </div>
  );
}
