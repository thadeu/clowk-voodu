# M9: alertas de tráfego

**Objetivo:** saber do problema antes de abrir a tela.

## Tarefas

1. Grupo **Traffic** em `AlertRule::METRIC_GROUPS`:
   - `traffic_5xx_rate`: acima de 5% por 5 minutos, com pelo menos 20 requisições no período;
   - `traffic_spike`: 5 vezes a mesma hora dos últimos 7 dias;
   - `waf_blocked`: mais de 500 em 10 minutos.
2. Alvo novo: host do ingress, além de servidor e pod.
3. Séries em `AlertEvaluator#fetch_series`, lidas de `traffic_requests` e `traffic_hourly`.
4. A mensagem traz host, taxa e path principal. **Nunca o IP**, porque ela sai do servidor por e-mail ou webhook.
5. Os interruptores da tela Configurations criam e removem essas regras. A edição fina continua em Alerts.

## Pronto quando

- Um 5xx forçado em um host de teste avisa em até 6 minutos e avisa de novo quando normaliza.
