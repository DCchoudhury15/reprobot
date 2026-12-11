/* tinyparse (flags version): reads a version byte and a flags byte and
 * says which features the file uses. */
#include <stdio.h>

__attribute__((noinline)) static int uses_compression(const unsigned char *hdr)
{
	if (hdr[1] & 0x01)
		return 1;
	return 0;
}

__attribute__((noinline)) static int parse_file(const char *path)
{
	unsigned char hdr[2];
	FILE *f = fopen(path, "rb");
	if (f == NULL)
		return -1;
	size_t size = fread(hdr, 1, sizeof(hdr), f);
	fclose(f);
	if (size != sizeof(hdr))
		return -1;
	if (uses_compression(hdr))
		printf("version %d, compressed\n", hdr[0]);
	else
		printf("version %d\n", hdr[0]);
	return 0;
}

int main(int argc, char **argv)
{
	if (argc != 2) {
		fprintf(stderr, "usage: tinyparse FILE\n");
		return 2;
	}
	if (parse_file(argv[1]) != 0) {
		fprintf(stderr, "tinyparse: bad input\n");
		return 1;
	}
	return 0;
}
