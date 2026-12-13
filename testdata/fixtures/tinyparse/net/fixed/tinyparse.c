/* tinyparse (network version): asks a server on 127.0.0.1 for a record and
 * prints its name. The reply is a length byte and the name.
 * argv[1] is the port. */
#include <arpa/inet.h>
#include <netinet/in.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <unistd.h>

#define NAME_SIZE 16

__attribute__((noinline)) static int parse_reply(const unsigned char *buf, size_t n)
{
	if (n < 1)
		return -1;
	size_t len = buf[0];
	if (len > n - 1 || len > NAME_SIZE)
		return -1;
	char *name = malloc(NAME_SIZE);
	if (name == NULL)
		return -1;
	memcpy(name, buf + 1, len);
	printf("name %.*s\n", (int)len, name);
	free(name);
	return 0;
}

__attribute__((noinline)) static int fetch(int port)
{
	int fd = socket(AF_INET, SOCK_STREAM, 0);
	if (fd < 0)
		return -1;
	struct sockaddr_in addr = {0};
	addr.sin_family = AF_INET;
	addr.sin_port = htons(port);
	addr.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
	if (connect(fd, (struct sockaddr *)&addr, sizeof(addr)) != 0 ||
	    write(fd, "GET\n", 4) != 4) {
		close(fd);
		return -1;
	}
	unsigned char buf[256];
	size_t n = 0;
	ssize_t r;
	while (n < sizeof(buf) && (r = read(fd, buf + n, sizeof(buf) - n)) > 0)
		n += r;
	close(fd);
	return parse_reply(buf, n);
}

int main(int argc, char **argv)
{
	if (argc != 2) {
		fprintf(stderr, "usage: tinyparse PORT\n");
		return 2;
	}
	if (fetch(atoi(argv[1])) != 0) {
		fprintf(stderr, "tinyparse: bad reply\n");
		return 1;
	}
	return 0;
}
