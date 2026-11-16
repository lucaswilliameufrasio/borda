# Borda

Console local para a borda de uma rede. Mostra por onde a casa está saindo, se a saída reserva por USB está pronta, e quem está na LAN. O RouterOS continua dono do resto.

A fatia 1 está no repositório: uma API em Go e um frontend SvelteKit, em português e inglês. Ela só lê. A fatia 2 prova a saída USB: sem confirmação, nada muda; com confirmação, só a rota comentada `borda-primary` pode ser desabilitada, e ela é reabilitada ao final. Um CHR 7.25.1 de laboratório, em 127.0.0.1, mostrou a rota padrão ativa e a checagem respondendo. A prova confirmada não começou, porque esse CHR não tem LTE nem o comentário `borda-primary`, e a rota do DHCP continuou ativa. A medida pela USB ainda não foi feita num roteador de verdade. A fatia 3 abre um aparelho da leitura atual: endereço, nome anunciado e o caminho ativo do roteador, sem gravar firewall nem rota. No CHR, isso foi o gateway visto por ARP. Visto agora, visto há pouco e ausente saem da última aparição, com 1 hora e 7 dias. A fatia 4 guarda a troca de caminho no hub, com hora e motivo. O roteador não é o arquivo. No CHR, com o cofre fechado, a tela de trocas abriu vazia e a rota padrão continuou ativa. Os motivos da lista fechada ficaram no teste: esse CHR não trocou de caminho e a prova não começa. Nada é apagado enquanto o tempo de guarda não estiver decidido. A fatia 5 responde pelo retrato filtrado e a única proposta é a prova da USB. Fora da lista, nada é executado. Sem confirmação, a prova não começa. O modelo ainda não foi escolhido. No CHR, com o cofre fechado, um pedido de export foi recusado e a rota padrão continuou ativa. A fatia 6 aprova o agent: o hub recebe o retrato e os eventos, e a senha fica no agent. No mesmo CHR, com o cofre fechado, a aprovação mostrou a sessão fechada e nenhuma troca, sem pedir senha. Um comando de escrita enviado ao hub não roda. O endereço do hub remoto fica sem escolha enquanto o console for local. O campo de checagem nasce vazio e mostra `1.1.1.1` como sugestão. A troca de caminho fica até o roteador sair do cadastro. A presença guarda uma linha por aparelho: visto agora na leitura, visto há pouco dentro de 1 hora, ausente até 7 dias. A licença é MIT. Uma WAN cadastrada usa o comentário `borda-wan-` seguido do nome. Sem confirmação, nada muda, e a rota `borda-primary` não é desabilitada. Não aponta para um roteador de produção. O plano está em [docs/plano-de-desenvolvimento.md](docs/plano-de-desenvolvimento.md).

## API

```sh
go test ./...
go run ./cmd/borda -listen 127.0.0.1:8787 -data ./data -reader memory
```

O modo `memory` não abre SSH. Ele responde por quatro endereços de exemplo: `connected.example`, `other.example`, `empty.example` e `offline.example`. Qualquer senha não vazia serve para esses exemplos. O modo `ssh`, que é o padrão, usa o host que a pessoa cadastrou e guarda a senha só na memória do processo.

A API escuta apenas em loopback. O cadastro fica em `./data`, que não entra no Git.

## Avisos

`data/notices.json` é opcional. Sem esse arquivo, o hub só guarda o histórico. Com ele, a instalação que grava a leitura publica um texto quando o caminho ativo muda: outra interface, outra distância ou outro gateway. A primeira leitura só marca a base. A leitura seguinte do mesmo caminho não publica de novo. Uma checagem que só passa a responder, ou a deixar de responder, também não publica.

O arquivo não leva a chave. Ele é `notices.json`, no diretório passado em `-data`. O processo lê esse arquivo ao abrir. Um arquivo gravado com o processo já aberto entra na próxima abertura. Ele aponta `discord` ou `telegram`, o modelo e um segredo já existente no Ciphera ou no Infisical. A `secret_key` desse arquivo é o nome da chave de envio. No cadastro do roteador, a chave do segredo é o nome da senha. São dois nomes no mesmo cofre. A chave de envio é lida com o token que desbloqueou o roteador. Esse token é um token de serviço do projeto e do ambiente escolhidos. A sessão de login não entra no cadastro. O modelo `ops.notice` está em `templates.json`, com as variáveis `title` e `text`, em Discord e em Telegram. O deploy do dashboard publica esse manifesto, com a chave de deploy, antes da versão nova receber tráfego. A chave de envio não publica modelo. A mensagem sai em `POST /v1/messages`, com `Idempotency-Key` e sem destinatário: o destino é o que já está ativo nesse canal.

O texto da troca diz o nome do roteador, a interface, a distância, se a checagem responde, se a reserva está no ar e a hora UTC em que a leitura viu a troca. O endereço do gateway fica de fora. O mesmo arquivo também publica um acesso novo, uma falha de entrada e uma versão nova. A primeira leitura guarda os acessos e a versão que já estão no roteador e não avisa. Um acesso seguinte avisa uma vez, com o usuário, a via, a hora do relógio do roteador e o endereço de origem. Se esse endereço é um aparelho da mesma leitura, o texto inclui o nome e o MAC. Se esse endereço é o da única sessão SSH do usuário que fez a leitura, o texto diz isso; outra via ou outro usuário nesse endereço diz que a máquina é a mesma. Uma falha de entrada sai em aviso separado, com os mesmos dados. Saem no máximo oito acessos novos por leitura. O firmware e os pacotes instalados avisam uma vez para cada conjunto novo, com a hora UTC da leitura. Uma versão disponível, diferente da instalada, avisa uma vez para cada número novo.

Se o serviço não responder, ou se a chave não abrir, a leitura e o histórico continuam. Esse aviso não é repetido. `"enabled": false` não publica. Um arquivo inválido impede a abertura.

Cada instalação configurada publica a própria leitura. Não há eleição. A máquina que só mostra o painel fica sem esse arquivo.

```json
{
  "enabled": true,
  "base_url": "https://avisos.example",
  "channel": "discord",
  "template": "ops.notice",
  "locale": "pt-BR",
  "vault": {
    "kind": "ciphera",
    "api_url": "https://cofre.example",
    "project_id": "projeto",
    "environment": "ambiente",
    "secret_key": "APPLICATION_KEY"
  }
}
```

## Frontend

```sh
cd web
npm install
npm test
npm run dev
```

O dev server usa `http://127.0.0.1:5173` e fala com `http://127.0.0.1:8787`. Para outro endereço, defina `PUBLIC_BORDA_API_URL`. Abrir um roteador mostra o nome na hora e `Carregando` enquanto a leitura SSH corre. A leitura fica nesta máquina.
