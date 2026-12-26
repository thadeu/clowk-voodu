# M7: telas do WAF

**Objetivo:** ver, criar e desligar regras em poucos cliques, inclusive do celular.

## Tarefas

1. Tela **Traffic WAF**: modo, KPIs, protections, regras com ordem, últimos matches.
2. Tela **New rule**: condições, hosts, ação, validade e o teste nas últimas 24h ao lado. O teste roda no Rails, sobre `traffic_requests`.
3. O botão principal é **Save and record only**. "Save and block now" é o secundário.
4. Avisos antes de salvar:
   - a regra pega o **seu** IP;
   - a regra pega mais de 20% do tráfego;
   - bloqueio de IP sem validade (sugerir 7 dias);
   - o país inclui Estados Unidos: pode pegar Googlebot, webhooks e monitores.
5. **Create WAF rule** no Analytics, com os filtros da tela já preenchidos.
6. Status de envio por servidor: "Sending", "Applied", "Failed" com o motivo e "Try again", e "Turned off on the server" quando alguém usou `vd waf off`.
7. Só Admin e Owner editam (capacidade `manage_waf`). Member vê as regras, sem IPs.

## Testes

- Member não edita nem pela URL.
- Um servidor falha ao receber: a tela não diz que deu certo.
- O teste no Rails e o Caddy concordam sobre o mesmo conjunto de requisições, em um arquivo de casos usado pelos dois repositórios.
- Regra que pega o IP de quem edita mostra o aviso.

## Pronto quando

- Do pico de 4xx no gráfico até a regra em `record`: menos de um minuto, no celular.
